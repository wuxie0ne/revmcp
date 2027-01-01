package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	hubauth "github.com/revmcp/revmcp/hub/internal/auth"
	"github.com/revmcp/revmcp/hub/internal/policy"
	"github.com/revmcp/revmcp/proto"
)

type operation struct {
	proto.FileRequest
	info           *sdkauth.TokenInfo
	target, method string
	current        func() bool
	instance       time.Time
	cached         *proto.FileResult
	deadline       time.Time
}

func parseInterval(raw string, size int) (int, int, bool) {
	v, ok := strings.CutPrefix(raw, "bytes=")
	if !ok {
		return 0, 0, false
	}
	a, b, ok := strings.Cut(v, "-")
	lo, e := strconv.Atoi(a)
	if !ok || e != nil || lo < 0 || lo >= size {
		return 0, 0, false
	}
	hi := size - 1
	if b != "" {
		hi, e = strconv.Atoi(b)
		if e != nil || hi < lo {
			return 0, 0, false
		}
		hi = min(hi, size-1)
	}
	return lo, hi - lo + 1, true
}

func (g *Gateway) admit(r *http.Request, trace string, cancel context.CancelFunc) (o operation, code int) {
	table := &g.transfers
	table.Lock()
	defer table.Unlock()
	now := time.Now()
	t := table.jobs[r.PathValue("id")]
	if t == nil || t.stale(now) {
		return o, 410
	}
	if !now.Before(t.expires) || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+t.token)) != 1 {
		return o, 401
	}
	o = operation{FileRequest: t.request, info: t.info, target: t.target, method: t.method, current: t.current, instance: t.instance}
	if !o.current() {
		return o, 403
	}
	suffix := r.PathValue("op")
	up := t.method == proto.MethodFSUpload
	resume := t.mode == "resumable"
	if !t.finished.IsZero() {
		if r.Method == "GET" && suffix == "status" || r.Method == "POST" && suffix == "complete" && up && resume {
			v := t.result
			o.cached = &v
			o.Op = "status"
			return o, 0
		}
		return o, 409
	}
	if t.canceled && r.Method != "DELETE" {
		return o, 410
	}
	if r.Method != "PUT" && (r.ContentLength != 0 || len(r.TransferEncoding) != 0) {
		return o, 400
	}
	switch {
	case r.Method == "DELETE" && suffix == "":
		o.Op = "cancel"
		t.canceled = true
		for _, stop := range t.active {
			stop()
		}
	case r.Method == "GET" && suffix == "status" && up:
		o.Op = "status"
	case r.Method == "POST" && suffix == "parts" && up && resume:
		o.Op = "init"
	case r.Method == "POST" && suffix == "complete" && up && resume:
		o.Op = "complete"
	case r.Method == "PUT" && up:
		if r.ContentLength < 0 || len(r.TransferEncoding) > 0 || r.ContentLength == 0 && r.Header.Get("Content-Length") == "" {
			return o, 411
		}
		if r.ContentLength > proto.MaxFileTransferBytes {
			return o, 413
		}
		if r.Header.Get("Content-Encoding") != "" {
			return o, 400
		}
		o.Length = o.Size
		if resume {
			index, e := strconv.Atoi(strings.TrimPrefix(suffix, "parts/"))
			if e != nil || !strings.HasPrefix(suffix, "parts/") {
				return o, 400
			}
			o.Op, o.Index, o.PartSHA = "part", index, r.Header.Get("X-Part-SHA256")
			o.Length = proto.PartLength(o.Size, index)
			if o.Length == 0 || !proto.ValidDigest(o.PartSHA) {
				return o, 400
			}
		} else if suffix == "" {
			o.Op = "put"
		} else {
			return o, 400
		}
		if int64(o.Length) != r.ContentLength {
			return o, 400
		}
	case r.Method == "HEAD" && suffix == "" && !up && resume:
		o.Op = "head"
	case r.Method == "GET" && suffix == "" && !up:
		if resume {
			if t.result.SHA256 == "" || r.Header.Get("If-Match") != strconv.Quote(t.result.SHA256) {
				return o, 412
			}
			var ok bool
			o.Size, o.SHA256 = t.result.Size, t.result.SHA256
			o.Offset, o.Length, ok = parseInterval(r.Header.Get("Range"), o.Size)
			if !ok {
				return o, 416
			}
			o.Op = "range"
		} else if r.Header.Get("Range") != "" {
			return o, 416
		} else {
			o.Op = "get"
		}
	default:
		return o, 409
	}
	if len(t.active) >= 4 && o.Op != "cancel" {
		return o, 429
	}
	if o.Op == "put" || o.Op == "get" {
		if t.used {
			return o, 409
		}
		t.used = true
	}
	if t.deadline.IsZero() {
		t.deadline = now.Add(proto.TransferLifetime)
	}
	o.deadline = t.deadline
	t.active[trace] = cancel
	return o, 0
}
func (g *Gateway) finish(o operation, trace string, out proto.FileResult, success bool) {
	table := &g.transfers
	table.Lock()
	defer table.Unlock()
	t := table.jobs[o.ID]
	delete(t.active, trace)
	if !t.finished.IsZero() {
		return
	}
	t.last = time.Now()
	if success && (out.Published || o.Op == "get" || o.Op == "head") {
		t.result = out
		if o.Op != "head" {
			t.finished = t.last
		}
	}
}

func transferCode(err error) int {
	var rpc *proto.RPCError
	if errors.As(err, &rpc) {
		switch rpc.Code {
		case proto.ErrCodeNotFound:
			return 404
		case proto.ErrCodeModeDenied, proto.ErrCodePolicyDenied:
			return 403
		case proto.ErrCodeInvalidArgument:
			return 400
		case "DIGEST":
			return 422
		case "CONFLICT":
			return 409
		case "BUSY":
			return 429
		}
	}
	switch {
	case errors.Is(err, proto.ErrDigest):
		return 422
	case errors.Is(err, proto.ErrBusy):
		return 429
	case errors.Is(err, context.DeadlineExceeded):
		return 504
	default:
		return 502
	}
}

func (g *Gateway) serveTransfer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	start, trace := time.Now(), newTraceID()
	parent, stop := context.WithCancel(r.Context())
	defer stop()
	o, code := g.admit(r, trace, stop)
	started := false
	defer func() {
		decision := "allow"
		if code != 0 {
			if code == 429 {
				w.Header().Set("Retry-After", "1")
			}
			decision = "deny"
			if !started {
				http.Error(w, http.StatusText(code), code)
			}
		}
		g.auditCall(trace, o.info, o.target, "transfer", map[string]any{"size": o.Length, "action": o.Op, "offset": o.Offset}, decision, "", nil, time.Since(start), false)
	}()
	if code != 0 {
		return
	}
	if o.cached != nil {
		writeReceipt(w, *o.cached, 200)
		return
	}
	var out proto.FileResult
	done := false
	defer func() {
		if !done {
			g.finish(o, trace, out, false)
		}
	}()
	entry, ok := g.registry.GetIn(hubauth.ChannelID(o.info), o.target)
	if !ok {
		code = 503
		return
	}
	if !entry.Info.StartedAt.Equal(o.instance) || checkTransferAgent(o.method, entry.Info) != nil {
		code = 409
		return
	}
	if o.Op == "complete" || o.Op == "head" {
		o.deadline = minTime(o.deadline, start.Add(120*time.Second))
	}
	ctx, cancel := context.WithDeadline(policy.WithTraceID(parent, trace), o.deadline)
	defer cancel()
	rc := http.NewResponseController(w)
	// Idle time is measured in actual body progress, not total request duration.
	timer := time.AfterFunc(proto.TransferIdle, cancel)
	defer timer.Stop()
	if o.Op == "complete" || o.Op == "head" {
		timer.Stop()
	}
	progress := func() { timer.Reset(proto.TransferIdle) }
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !o.current() {
					cancel()
					return
				}
			}
		}
	}()
	stopped := make(chan struct{})
	unblock := context.AfterFunc(ctx, func() { defer close(stopped); _ = rc.SetReadDeadline(time.Now()); _ = rc.SetWriteDeadline(time.Now()) })
	defer func() {
		if !unblock() {
			<-stopped
		}
	}()
	var digest string
	tail := &lastByte{dst: w, progress: progress}
	switch o.Op {
	case "put", "part":
		o.Exchange = func(stream io.ReadWriter, ready proto.FileResult) error {
			if ready.Size != o.Length {
				return proto.ErrDigest
			}
			sum, err := proto.SendFile(stream, &progressReader{r.Body, progress}, o.Length)
			if err != nil {
				return err
			}
			var extra [1]byte
			n, e := r.Body.Read(extra[:])
			want := o.SHA256
			if o.Op == "part" {
				want = o.PartSHA
			}
			if n != 0 || e != io.EOF || sum != want {
				return proto.ErrDigest
			}
			if ctx.Err() != nil || !o.current() {
				return context.Canceled
			}
			timer.Reset(120 * time.Second)
			return proto.WriteFrame(stream, sum)
		}
	case "get", "range":
		o.Exchange = func(stream io.ReadWriter, ready proto.FileResult) error {
			if !proto.ValidSize(ready.Size) || o.Op == "range" && ready.Size != o.Length {
				return proto.ErrDigest
			}
			o.Length = ready.Size
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", "attachment")
			w.Header().Set("Content-Length", strconv.Itoa(o.Length))
			started = true
			if o.Op == "range" {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", o.Offset, o.Offset+o.Length-1, o.Size))
				w.Header().Set("ETag", strconv.Quote(o.SHA256))
				w.WriteHeader(206)
			} else {
				w.WriteHeader(200)
			}
			var err error
			digest, err = proto.ReceiveFile(tail, stream, o.Length)
			return err
		}
	}
	if err := entry.Caller.Call(ctx, o.method, o.FileRequest, &out); err != nil {
		code = transferCode(err)
		return
	}
	if !proto.ValidSize(out.Size) {
		code = 502
		return
	}
	switch o.Op {
	case "get", "range":
		if digest == "" || digest != out.SHA256 || out.Size != o.Length {
			code = 502
			return
		}
	case "head":
		if !proto.ValidDigest(out.SHA256) {
			code = 502
			return
		}
	case "put", "complete":
		if !out.Published || out.Size != o.Size || out.SHA256 != o.SHA256 {
			code = 502
			return
		}
	case "part":
		if out.Size != o.Length || out.SHA256 != o.PartSHA {
			code = 502
			return
		}
	}
	g.finish(o, trace, out, true)
	done = true
	switch o.Op {
	case "get", "range":
		if len(tail.pending) > 0 {
			if _, err := w.Write(tail.pending); err != nil {
				code = 502
			}
		}
	case "head":
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("ETag", strconv.Quote(out.SHA256))
		w.Header().Set("Content-Length", strconv.Itoa(out.Size))
		w.WriteHeader(200)
	case "put":
		writeReceipt(w, out, 201)
	default:
		writeReceipt(w, out, 200)
	}
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func writeReceipt(w http.ResponseWriter, out proto.FileResult, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

type progressReader struct {
	io.Reader
	progress func()
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, e := p.Reader.Read(b)
	if n > 0 {
		p.progress()
	}
	return n, e
}

// Keep the response incomplete until both digests and the Agent receipt agree.
type lastByte struct {
	dst      io.Writer
	pending  []byte
	progress func()
}

func (w *lastByte) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if len(w.pending) > 0 {
		if _, e := w.dst.Write(w.pending); e != nil {
			return 0, e
		}
	}
	if _, e := w.dst.Write(b[:len(b)-1]); e != nil {
		return 0, e
	}
	w.pending = append(w.pending[:0], b[len(b)-1])
	w.progress()
	return len(b), nil
}
