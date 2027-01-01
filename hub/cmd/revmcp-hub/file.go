package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/revmcp/revmcp/proto"
)

type bearerTransport struct {
	token string
}

func (t bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	resp, err := http.DefaultTransport.RoundTrip(clone)
	if err == nil {
		resp.Body = http.MaxBytesReader(nil, resp.Body, 1024*1024)
	}
	return resp, err
}

func runFile(args []string) error {
	if len(args) == 0 || (args[0] != "upload" && args[0] != "download") {
		return errors.New("expected subcommand: file upload | download")
	}
	action := args[0]
	flags := flag.NewFlagSet("file "+action, flag.ContinueOnError)
	endpoint := flags.String("endpoint", "", "Hub MCP endpoint URL")
	target := flags.String("target", "", "Target ID when using the aggregated /mcp endpoint")
	local := flags.String("local", "", "Local file path")
	remote := flags.String("remote", "", "Absolute remote file path")
	overwrite := flags.Bool("overwrite", false, "Replace the destination file if it already exists")
	parallel := flags.Int("parallel", 1, "Concurrent parts (1, 2, or 4)")
	resumable := flags.Bool("resumable", false, "Retry interrupted segments")
	resumeID := flags.String("transfer-id", "", "Resume a prior upload by ID")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *local == "" || *remote == "" || flags.NArg() != 0 {
		return errors.New("--local and --remote are required")
	}
	if err := checkFileEndpoint(*endpoint, *target); err != nil {
		return err
	}
	token := os.Getenv("REVMCP_BEARER_TOKEN")
	if token == "" {
		return errors.New("REVMCP_BEARER_TOKEN is required")
	}

	if *parallel != 1 && *parallel != 2 && *parallel != 4 {
		return errors.New("--parallel must be 1, 2 or 4")
	}
	if *resumeID != "" && action != "upload" {
		return errors.New("--transfer-id is for uploads")
	}
	params := map[string]any{"path": *remote}
	if *resumable || *parallel > 1 || *resumeID != "" {
		params["mode"] = "resumable"
	}
	var source *os.File
	var meta proto.FileResult
	if action == "upload" {
		f, e := os.OpenFile(*local, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if e != nil {
			return e
		}
		defer func() { _ = f.Close() }()
		info, e := f.Stat()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() || info.Size() > proto.MaxFileTransferBytes {
			return errors.New("expected regular file up to 100 MB")
		}
		source = f
		meta.Size = int(info.Size())
		meta.SHA256, e = hashSection(f, 0, meta.Size)
		if e != nil {
			return e
		}
		params["size"], params["sha256"], params["overwrite"] = meta.Size, meta.SHA256, *overwrite
	}
	if *resumeID != "" {
		params = map[string]any{"transfer_id": *resumeID}
	}
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, proto.TransferLifetime)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "revmcp-file", Version: version}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: *endpoint,
		HTTPClient: &http.Client{
			Transport: bearerTransport{token: token},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()
	u, _ := url.Parse(*endpoint)
	x := &fileClient{session: session, action: action, target: *target, origin: u.Scheme + "://" + u.Host}
	if err = x.prepare(ctx, params); err != nil {
		return err
	}
	if x.ticket.Path != *remote || action == "upload" && (x.ticket.SHA256 != meta.SHA256 || x.ticket.Overwrite != *overwrite) {
		return errors.New("ticket does not match path, digest or overwrite policy")
	}
	if *resumeID != "" && (x.ticket.ID != *resumeID || x.ticket.Mode != "resumable") {
		return errors.New("expected resumable upload")
	}
	if action == "upload" {
		meta, err = x.upload(ctx, source, meta, *parallel)
	} else {
		meta, err = x.download(ctx, *local, *overwrite, *parallel)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(meta)
}

func checkFileEndpoint(endpoint, target string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u == nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return errors.New("--endpoint must be an HTTP(S) MCP URL without embedded credentials")
	}
	if strings.HasSuffix(u.Path, "/mcp") {
		if target == "" {
			return errors.New("--target is required with the aggregated /mcp endpoint")
		}
	} else if target != "" {
		return errors.New("omit --target when using an isolated /mcp/{target_id} endpoint")
	}
	return nil
}

type fileClient struct {
	session                *mcp.ClientSession
	action, target, origin string
	mu                     sync.Mutex
	ticket                 proto.Ticket
}

func (x *fileClient) prepare(ctx context.Context, params map[string]any) error {
	if x.target != "" {
		params["target_id"] = x.target
	}
	result, err := x.session.CallTool(ctx, &mcp.CallToolParams{Name: "prepare_" + x.action, Arguments: params})
	if err != nil {
		return err
	}
	if result.IsError {
		if len(result.Content) > 0 {
			if v, ok := result.Content[0].(*mcp.TextContent); ok {
				return errors.New(v.Text)
			}
		}
		return errors.New("file preparation failed")
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return err
	}
	var t proto.Ticket
	if err = json.Unmarshal(raw, &t); err != nil {
		return err
	}
	if len(t.ID) != 48 || strings.ContainsAny(t.ID, "/?#") || t.URL != "/transfer/"+t.ID || t.Token == "" || t.PartSize != proto.PartSize || t.Parallel < 1 || x.ticket.ID != "" && t.ID != x.ticket.ID {
		return errors.New("invalid file ticket")
	}
	x.ticket = t
	return nil
}
func hashSection(f *os.File, off, n int) (string, error) {
	hash := sha256.New()
	if _, e := io.CopyN(hash, io.NewSectionReader(f, int64(off), int64(n)), int64(n)); e != nil {
		return "", e
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

var transferHTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// build is called again only after an expired ticket is rejected before admission.
func (x *fileClient) request(ctx context.Context, method, suffix string, build func(*http.Request)) (*http.Response, error) {
	for attempt := 0; attempt < 2; attempt++ {
		x.mu.Lock()
		ticket := x.ticket
		x.mu.Unlock()
		req, err := http.NewRequestWithContext(ctx, method, x.origin+ticket.URL+suffix, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+ticket.Token)
		req.Header.Set("Accept-Encoding", "identity")
		if build != nil {
			build(req)
		}
		resp, err := transferHTTP.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 401 && resp.StatusCode != 429 && resp.StatusCode != 408 {
			return nil, fmt.Errorf("%w: HTTP %d", proto.ErrConflict, resp.StatusCode)
		}
		if resp.StatusCode != 401 {
			return nil, fmt.Errorf("transfer %s %s: HTTP %d", method, suffix, resp.StatusCode)
		}
		x.mu.Lock()
		if x.ticket.Token == ticket.Token {
			err = x.prepare(ctx, map[string]any{"transfer_id": ticket.ID})
		}
		x.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	return nil, errors.New("transfer ticket rejected")
}
func (x *fileClient) receipt(ctx context.Context, method, suffix string, build func(*http.Request)) (res proto.FileResult, err error) {
	resp, err := x.request(ctx, method, suffix, build)
	if err != nil {
		return res, err
	}
	defer func() { _ = resp.Body.Close() }()
	err = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&res)
	return res, err
}

func runParts(ctx context.Context, n, parallel int, fn func(context.Context, int) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var fail error
	var once sync.Once
	for worker := 0; worker < parallel; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := worker; i < n; i += parallel {
				for attempt := 0; attempt < 3; attempt++ {
					if ctx.Err() != nil {
						return
					}
					err := fn(ctx, i)
					if err == nil {
						break
					}
					if attempt == 2 || errors.Is(err, proto.ErrConflict) || errors.Is(err, proto.ErrDigest) {
						once.Do(func() { fail = err; cancel() })
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Second << attempt):
					}
				}
			}
		}()
	}
	wg.Wait()
	if fail != nil {
		return fail
	}
	return ctx.Err()
}

func (x *fileClient) upload(ctx context.Context, file *os.File, meta proto.FileResult, parallel int) (proto.FileResult, error) {
	var res proto.FileResult
	var err error
	put := func(ctx context.Context, suffix string, off, n int, sum string) (proto.FileResult, error) {
		return x.receipt(ctx, "PUT", suffix, func(r *http.Request) {
			if n > 0 {
				r.Body = io.NopCloser(io.NewSectionReader(file, int64(off), int64(n)))
			}
			r.ContentLength = int64(n)
			if suffix != "" {
				r.Header.Set("X-Part-SHA256", sum)
			}
		})
	}
	if x.ticket.Mode == "resumable" {
		_, _ = fmt.Fprintln(os.Stderr, "transfer_id:", x.ticket.ID)
		init, e := x.receipt(ctx, "POST", "/parts", nil)
		if e != nil {
			return res, e
		}
		if init.Size != meta.Size {
			return res, proto.ErrConflict
		}
		err = runParts(ctx, proto.PartCount(meta.Size), min(parallel, x.ticket.Parallel), func(ctx context.Context, i int) error {
			if slices.Contains(init.Parts, i) {
				return nil
			}
			off, n := i*proto.PartSize, proto.PartLength(meta.Size, i)
			sum, e := hashSection(file, off, n)
			if e != nil {
				return e
			}
			part, e := put(ctx, "/parts/"+strconv.Itoa(i), off, n, sum)
			if e == nil && (part.Size != n || part.SHA256 != sum) {
				return proto.ErrDigest
			}
			return e
		})
		if err != nil {
			return res, err
		}
		res, err = x.receipt(ctx, "POST", "/complete", nil)
	} else {
		res, err = put(ctx, "", 0, meta.Size, meta.SHA256)
	}
	if err != nil {
		prior, e := x.receipt(ctx, "GET", "/status", nil)
		if e != nil || !prior.Published {
			return res, fmt.Errorf("could not confirm publication, check destination before retry: %w", err)
		}
		res = prior
	}
	if !res.Published || res.SHA256 != meta.SHA256 || res.Size != meta.Size {
		return res, proto.ErrDigest
	}
	if res.Durability == "unknown" {
		return res, errors.New("file published, directory sync failed; do not retry")
	}
	return res, nil
}
func (x *fileClient) download(ctx context.Context, path string, overwrite bool, parallel int) (meta proto.FileResult, err error) {
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() || !overwrite {
			return meta, errors.New("local destination exists")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return meta, e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".revmcp-download-*")
	if e != nil {
		return meta, e
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if x.ticket.Mode == "resumable" {
		head, e := x.request(ctx, "HEAD", "", nil)
		if e != nil {
			return meta, e
		}
		_ = head.Body.Close()
		defer func() {
			cleanup, stop := context.WithTimeout(ctx, 5*time.Second)
			defer stop()
			if response, err := x.request(cleanup, "DELETE", "", nil); err == nil {
				_ = response.Body.Close()
			}
		}()
		tag := head.Header.Get("ETag")
		meta.SHA256, e = strconv.Unquote(tag)
		meta.Size = int(head.ContentLength)
		if e != nil || !proto.ValidDigest(meta.SHA256) || !proto.ValidSize(meta.Size) {
			return meta, proto.ErrDigest
		}
		err = runParts(ctx, proto.PartCount(meta.Size), min(parallel, x.ticket.Parallel), func(ctx context.Context, i int) error {
			off, n := i*proto.PartSize, proto.PartLength(meta.Size, i)
			interval := fmt.Sprintf("%d-%d", off, off+n-1)
			resp, e := x.request(ctx, "GET", "", func(r *http.Request) {
				r.Header.Set("Range", "bytes="+interval)
				r.Header.Set("If-Match", tag)
			})
			if e != nil {
				return e
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != 206 || resp.Header.Get("Content-Range") != "bytes "+interval+"/"+strconv.Itoa(meta.Size) || resp.Header.Get("ETag") != tag || resp.ContentLength != int64(n) {
				return proto.ErrConflict
			}
			_, e = io.CopyN(io.NewOffsetWriter(f, int64(off)), resp.Body, int64(n))
			return e
		})
		if err != nil {
			return meta, err
		}
	} else {
		resp, e := x.request(ctx, "GET", "", nil)
		if e != nil {
			return meta, e
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != 200 || !proto.ValidSize(int(resp.ContentLength)) {
			return meta, proto.ErrDigest
		}
		if _, e = io.CopyN(f, resp.Body, resp.ContentLength); e != nil {
			return meta, e
		}
		meta, e = x.receipt(ctx, "GET", "/status", nil)
		if e != nil {
			return meta, e
		}
		if int64(meta.Size) != resp.ContentLength {
			return meta, proto.ErrDigest
		}
	}
	sum, e := hashSection(f, 0, meta.Size)
	if e != nil {
		return meta, e
	}
	if sum != meta.SHA256 {
		return meta, proto.ErrDigest
	}
	if e = f.Sync(); e != nil {
		return meta, e
	}
	if e = f.Close(); e != nil {
		return meta, e
	}
	if err = ctx.Err(); err != nil {
		return meta, err
	}
	if overwrite {
		return meta, os.Rename(f.Name(), path)
	}
	return meta, os.Link(f.Name(), path)
}
