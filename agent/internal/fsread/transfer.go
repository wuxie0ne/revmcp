package fsread

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/revmcp/revmcp/proto"
)

// openDownload applies the same path rules as Read, with a binary-safe size limit.
func (r *Reader) openDownload(path string) (*os.File, error) {
	path, err := transferPath(path)
	if err != nil {
		return nil, err
	}
	if err := r.checkPathPolicy(path); err != nil {
		return nil, err
	}
	parent, err := openTransferParent(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = parent.Close() }()
	// O_PATH pins the inode for inspection without opening a device or FIFO for I/O.
	const oPath = 0x200000
	fd, err := syscall.Openat(int(parent.Fd()), filepath.Base(path), oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	handle := os.NewFile(uintptr(fd), path)
	defer func() { _ = handle.Close() }()
	stat, err := handle.Stat()
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > proto.MaxFileTransferBytes {
		return nil, fmt.Errorf("%w: expected a regular file of at most %d bytes", ErrInvalidPath, proto.MaxFileTransferBytes)
	}
	file, err := os.Open(descriptorPath(handle))
	if err != nil {
		return nil, err
	}
	return file, nil
}
func transferPath(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) || len(path) > 4096 {
		return "", fmt.Errorf("%w: expected an absolute file path of at most 4096 bytes", ErrInvalidPath)
	}
	cleaned := filepath.Clean(path)
	if cleaned != path || cleaned == "/" {
		return "", fmt.Errorf("%w: expected a clean path to a file", ErrInvalidPath)
	}
	return cleaned, nil
}

func openTransferParent(path string) (*os.File, error) {
	const flags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open("/", flags, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(filepath.Dir(path), "/"), "/") {
		if part == "" {
			continue
		}
		next, err := syscall.Openat(fd, part, flags, 0)
		_ = syscall.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), filepath.Dir(path)), nil
}

func descriptorPath(file *os.File) string {
	return fmt.Sprintf("/proc/self/fd/%d", file.Fd())
}

func checkUploadDestination(path string, overwrite bool) error {
	stat, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() {
		return fmt.Errorf("%w: destination is not a regular file", ErrInvalidPath)
	}
	if !overwrite {
		return os.ErrExist
	}
	return nil
}

// Transfers owns the open descriptors for a single Agent process. Jobs survive
// reconnects, never process restarts. The mutex protects membership and leases.
type Transfers struct {
	reader  *Reader
	journal *journal
	mu      sync.Mutex
	jobs    map[string]*job
	slots   chan struct{}
}
type job struct {
	mu         sync.Mutex
	path       string
	upload     bool
	size       int
	digest     string
	overwrite  bool
	file       *os.File
	initial    os.FileInfo
	stage      *stage
	parts      map[int]string
	writing    map[int]bool
	receipt    *proto.FileResult
	refs       int
	discard    bool
	born, last time.Time
}

func NewTransfers(ctx context.Context, r *Reader, dir string) (*Transfers, error) {
	t := &Transfers{reader: r, jobs: make(map[string]*job), slots: make(chan struct{}, 4)}
	var err error
	if dir != "" {
		r.denyPatterns = append(r.denyPatterns, dir)
		t.journal, err = openJournal(dir, r)
	}
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case now := <-tick.C:
				t.sweep(now)
			case <-ctx.Done():
				t.sweep(time.Now().Add(2 * time.Hour))
				return
			}
		}
	}()
	return t, err
}

func (t *Transfers) sweep(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, j := range t.jobs {
		if j.refs != 0 {
			continue
		}
		if j.receipt != nil {
			if now.Sub(j.last) >= proto.ReceiptTTL {
				delete(t.jobs, id)
			}
		} else if now.Sub(j.last) >= 15*time.Minute || now.Sub(j.born) >= proto.TransferLifetime {
			j.close()
			delete(t.jobs, id)
		}
	}
}
func (j *job) close() {
	if j.file != nil {
		_ = j.file.Close()
		j.file = nil
	}
	if j.stage != nil {
		j.stage.cleanup()
		j.stage = nil
	}
}
func (t *Transfers) acquire(f proto.FileRequest, up bool) (*job, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	j := t.jobs[f.ID]
	if j == nil {
		if f.Op != "init" && f.Op != "put" && f.Op != "head" {
			return nil, os.ErrNotExist
		}
		if len(t.jobs) >= 512 {
			return nil, proto.ErrBusy
		}
		count, reserved := 0, 0
		for _, other := range t.jobs {
			if other.refs == 0 && other.receipt != nil {
				continue
			}
			count++
			if other.upload {
				reserved += other.size
			}
		}
		if count >= 32 || up && reserved+f.Size > 4*proto.MaxFileTransferBytes {
			return nil, proto.ErrBusy
		}
		now := time.Now()
		j = &job{path: f.Path, upload: up, size: f.Size, digest: f.SHA256, overwrite: f.Overwrite, born: now, last: now, parts: map[int]string{}, writing: map[int]bool{}}
		t.jobs[f.ID] = j
	}
	if j.upload != up || j.path != f.Path || up && (j.size != f.Size || j.digest != f.SHA256 || j.overwrite != f.Overwrite) {
		return nil, proto.ErrConflict
	}
	if j.discard || j.refs > 0 && f.Op != "part" && f.Op != "range" && f.Op != "status" && f.Op != "cancel" {
		return nil, proto.ErrConflict
	}
	if f.Op == "cancel" {
		j.discard = true
	}
	j.refs++
	return j, nil
}

func (t *Transfers) Handle(ctx context.Context, req proto.Request) (res proto.FileResult, err error) {
	select {
	case t.slots <- struct{}{}:
		defer func() { <-t.slots }()
	default:
		return res, proto.ErrBusy
	}
	var f proto.FileRequest
	if json.Unmarshal(req.Params, &f) != nil || len(f.ID) != 48 || !proto.ValidSize(f.Size) {
		return res, ErrInvalidPath
	}
	if _, e := transferPath(f.Path); e != nil {
		return res, e
	}
	up := req.Method == proto.MethodFSUpload
	if up {
		if !proto.ValidDigest(f.SHA256) {
			return res, proto.ErrDigest
		}
		if e := t.reader.checkDeniedPaths(f.Path, f.Path); e != nil {
			return res, e
		}
		if f.Op != "put" && f.Op != "part" {
			req.Watch()
		}
	} else if f.Op == "get" {
		file, e := t.reader.openDownload(f.Path)
		if e != nil {
			return res, e
		}
		defer func() { _ = file.Close() }()
		stat, e := file.Stat()
		if e != nil {
			return res, e
		}
		return sendDownload(req, file, stat, 0, int(stat.Size()))
	} else if e := t.reader.checkPathPolicy(f.Path); e != nil {
		return res, e
	}
	j, e := t.acquire(f, up)
	if e != nil {
		if f.Op == "cancel" && errors.Is(e, os.ErrNotExist) {
			return res, nil
		}
		return res, e
	}
	defer func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		j.refs--
		if f.Op == "put" && err != nil {
			j.discard = true
		}
		if j.refs == 0 {
			if j.receipt == nil || j.stage != nil {
				j.last = time.Now()
			}
			if j.receipt != nil || j.discard || j.file == nil {
				j.close()
				if j.receipt == nil {
					delete(t.jobs, f.ID)
				}
			}
		}
	}()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.receipt != nil {
		if f.Op == "status" || f.Op == "complete" {
			return *j.receipt, nil
		}
		return res, proto.ErrConflict
	}
	if f.Op == "cancel" {
		return res, nil
	}
	if !up {
		return j.download(ctx, t.reader, req, f)
	}
	return j.uploadFile(ctx, t.journal, req, f)
}

func (j *job) download(ctx context.Context, reader *Reader, req proto.Request, f proto.FileRequest) (res proto.FileResult, err error) {
	switch f.Op {
	case "head":
		if j.file == nil {
			file, e := reader.openDownload(f.Path)
			if e != nil {
				return res, e
			}
			stat, e := file.Stat()
			if e != nil {
				_ = file.Close()
				return res, e
			}
			if !proto.ValidSize(int(stat.Size())) {
				_ = file.Close()
				return res, ErrInvalidPath
			}
			digest, e := hashFile(ctx, file, int(stat.Size()))
			if e != nil || !unchanged(file, stat) {
				_ = file.Close()
				return res, proto.ErrConflict
			}
			j.file, j.initial, j.size, j.digest = file, stat, int(stat.Size()), digest
		}
		return proto.FileResult{Size: j.size, SHA256: j.digest}, nil
	case "range":
		if j.file == nil || f.SHA256 != j.digest || f.Offset < 0 || f.Offset >= j.size || f.Length <= 0 || f.Length > j.size-f.Offset {
			return res, proto.ErrConflict
		}
		j.mu.Unlock()
		defer j.mu.Lock()
		return sendDownload(req, j.file, j.initial, f.Offset, f.Length)
	default:
		return res, ErrInvalidPath
	}
}

func (j *job) uploadFile(ctx context.Context, log *journal, req proto.Request, f proto.FileRequest) (res proto.FileResult, err error) {
	if f.Op == "init" || f.Op == "put" {
		if j.file == nil {
			if log == nil {
				return res, errors.New("upload state directory unavailable")
			}
			st, file, e := log.create(f)
			if e != nil {
				return res, e
			}
			j.stage, j.file = st, file
		} else if f.Op == "put" {
			return res, proto.ErrConflict
		}
	}
	if j.file == nil {
		return res, proto.ErrConflict
	}
	switch f.Op {
	case "init", "status":
		for i := 0; i < proto.PartCount(j.size); i++ {
			if j.parts[i] != "" {
				res.Parts = append(res.Parts, i)
			}
		}
		res.Size = j.size
		return res, nil
	case "put", "part":
		n, off, want := f.Size, 0, f.SHA256
		var duplicate bool
		if f.Op == "part" {
			n = proto.PartLength(j.size, f.Index)
			want = f.PartSHA
			if n == 0 || !proto.ValidDigest(want) || j.writing[f.Index] {
				return res, proto.ErrConflict
			}
			off = f.Index * proto.PartSize
			if previous := j.parts[f.Index]; previous != "" {
				if previous != want {
					return res, proto.ErrConflict
				}
				duplicate = true
			}
		}
		j.writing[f.Index] = true
		j.mu.Unlock()
		var dst io.Writer = io.NewOffsetWriter(j.file, int64(off))
		if duplicate {
			dst = io.Discard
		}
		e := receiveUpload(req, dst, n, want)
		j.mu.Lock()
		delete(j.writing, f.Index)
		if e != nil {
			return res, e
		}
		if f.Op == "part" {
			j.parts[f.Index] = want
			return proto.FileResult{Size: n, SHA256: want}, nil
		}
	case "complete":
		if len(j.parts) != proto.PartCount(j.size) || len(j.writing) != 0 {
			return res, proto.ErrConflict
		}
		digest, e := hashFile(ctx, j.file, j.size)
		if e != nil {
			return res, e
		}
		if digest != j.digest {
			return res, proto.ErrDigest
		}
	default:
		return res, ErrInvalidPath
	}
	if e := j.file.Sync(); e != nil {
		return res, e
	}
	if e := j.file.Close(); e != nil {
		return res, e
	}
	j.file = nil
	res, err = j.stage.publish(ctx, f)
	if err == nil {
		j.receipt = &res
	}
	return res, err
}

func receiveUpload(req proto.Request, dst io.Writer, n int, want string) error {
	if err := proto.WriteFrame(req.Stream, proto.Response{ID: req.ID, Ready: &proto.FileResult{Size: n}}); err != nil {
		return err
	}
	sum, err := proto.ReceiveFile(dst, req.Stream, n)
	if err != nil {
		return err
	}
	var commit string
	if err = proto.ReadFrame(req.Stream, &commit); err != nil {
		return err
	}
	req.Watch()
	if sum != want || commit != sum {
		return proto.ErrDigest
	}
	return nil
}

func unchanged(file *os.File, initial os.FileInfo) bool {
	st, e := file.Stat()
	if e != nil {
		return false
	}
	a, ok := initial.Sys().(*syscall.Stat_t)
	b, valid := st.Sys().(*syscall.Stat_t)
	return ok && valid && os.SameFile(st, initial) && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func sendDownload(req proto.Request, file *os.File, stat os.FileInfo, off, n int) (out proto.FileResult, err error) {
	if !unchanged(file, stat) || !proto.ValidSize(n) {
		return out, proto.ErrConflict
	}
	out.Size = n
	if err = proto.WriteFrame(req.Stream, proto.Response{ID: req.ID, Ready: &out}); err != nil {
		return out, err
	}
	out.SHA256, err = proto.SendFile(req.Stream, io.NewSectionReader(file, int64(off), int64(n)), n)
	if err == nil && !unchanged(file, stat) {
		err = proto.ErrConflict
	}
	return out, err
}

func hashFile(ctx context.Context, file *os.File, n int) (string, error) {
	h := sha256.New()
	src := io.NewSectionReader(file, 0, int64(n))
	for n > 0 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		count, err := io.CopyN(h, src, int64(min(n, proto.BlockSize)))
		if err != nil {
			return "", err
		}
		n -= int(count)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
