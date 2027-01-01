package fsread

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/revmcp/revmcp/proto"
)

const (
	defaultTailLines  = 200
	defaultMaxMatches = 100
	hardMaxMatches    = 500
	maxScanBytes      = 32 << 20
	maxScanLineBytes  = 64 * 1024
)

var (
	// ErrInvalidPath indicates a missing or unsupported path (e.g., directory, FIFO, or device file).
	ErrInvalidPath = errors.New("fsread: invalid or unsupported file path")
	// ErrPathDenied indicates the path was blocked by agent allow/deny path policy.
	ErrPathDenied = errors.New("fsread: path denied by policy")
)

// DefaultDenyPaths protects high-value host credential files even in readonly mode.
var DefaultDenyPaths = []string{
	"/etc/shadow",
	"/etc/shadow-",
	"/etc/gshadow",
	"/etc/gshadow-",
	"/proc/*/environ",
	"/proc/*/mem",
	"/proc/kcore",
	"/root/.ssh/*",
	"/home/*/.ssh/*",
	"/etc/kubernetes/pki/*",
}

// Policy controls which filesystem paths the agent permits for fs.read and fs.grep.
type Policy struct {
	AllowPaths    []string
	DenyPaths     []string
	NoDefaultDeny bool
}

// DefaultPolicy returns a Policy enforcing DefaultDenyPaths.
func DefaultPolicy() Policy {
	return Policy{}
}

// Reader performs policy-checked, bounded file reads and regex grep operations.
type Reader struct {
	allowPatterns []string
	denyPatterns  []string
}

// NewReader constructs a Reader enforcing p (combining DefaultDenyPaths unless NoDefaultDeny is true).
func NewReader(p Policy) *Reader {
	var denies []string
	if !p.NoDefaultDeny {
		denies = append(denies, DefaultDenyPaths...)
	}
	for _, pat := range p.DenyPaths {
		if trimmed := strings.TrimSpace(pat); trimmed != "" {
			denies = append(denies, filepath.Clean(trimmed))
		}
	}

	var allows []string
	for _, pat := range p.AllowPaths {
		if trimmed := strings.TrimSpace(pat); trimmed != "" {
			allows = append(allows, filepath.Clean(trimmed))
		}
	}

	return &Reader{
		allowPatterns: allows,
		denyPatterns:  denies,
	}
}

// Read is a convenience wrapper using DefaultPolicy.
func Read(req proto.FSReadRequest) (*proto.FSReadResult, error) {
	return NewReader(DefaultPolicy()).Read(req)
}

// Grep is a convenience wrapper using DefaultPolicy.
func Grep(req proto.FSGrepRequest) (*proto.FSGrepResult, error) {
	return NewReader(DefaultPolicy()).Grep(context.Background(), req)
}

func clampMaxBytes(v int) int {
	if v <= 0 {
		return proto.DefaultMaxOutputBytes
	}
	if v > proto.HardMaxOutputBytes {
		return proto.HardMaxOutputBytes
	}
	return v
}

func (r *Reader) checkPathPolicy(cleanedPath string) error {
	candidates := []string{cleanedPath}
	if resolved, err := filepath.EvalSymlinks(cleanedPath); err == nil && resolved != "" && resolved != cleanedPath {
		candidates = append(candidates, filepath.Clean(resolved))
	}

	for _, candidate := range candidates {
		if err := r.checkDeniedPaths(cleanedPath, candidate); err != nil {
			return err
		}
	}

	if len(r.allowPatterns) > 0 {
		// Check the canonical resolved path (last candidate) against allowPatterns.
		target := candidates[len(candidates)-1]
		allowed := false
		for _, allow := range r.allowPatterns {
			if matchPathPattern(allow, target) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("%w: %q is outside configured --allow-path rules", ErrPathDenied, cleanedPath)
		}
	}

	return nil
}

func (r *Reader) checkDeniedPaths(path, candidate string) error {
	if strings.HasPrefix(filepath.Base(candidate), ".revmcp-upload-") {
		return ErrPathDenied
	}
	for _, deny := range r.denyPatterns {
		if matchPathPattern(deny, candidate) {
			return fmt.Errorf("%w: %q matches deny rule %q", ErrPathDenied, path, deny)
		}
	}
	return nil
}

func matchPathPattern(pattern, candidate string) bool {
	if pattern == candidate {
		return true
	}
	if matched, err := path.Match(pattern, candidate); err == nil && matched {
		return true
	}
	// Support recursive prefix rules when pattern ends with "/*" (e.g. "/var/log/*") or is a directory prefix.
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "*")
		if strings.HasPrefix(candidate, prefix) {
			return true
		}
		// Handle wildcard intermediate directories such as "/home/*/.ssh/*".
		dirPat := strings.TrimSuffix(pattern, "/*")
		for cur := path.Dir(candidate); cur != "/" && cur != "."; cur = path.Dir(cur) {
			if matched, err := path.Match(dirPat, cur); err == nil && matched {
				return true
			}
		}
	}
	if strings.HasPrefix(candidate, pattern+"/") {
		return true
	}
	return false
}

func (r *Reader) openSafeFile(rawPath string) (*os.File, os.FileInfo, error) {
	if strings.TrimSpace(rawPath) == "" {
		return nil, nil, fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	cleaned := filepath.Clean(rawPath)
	if err := r.checkPathPolicy(cleaned); err != nil {
		return nil, nil, err
	}

	fi, err := os.Stat(cleaned)
	if err != nil {
		return nil, nil, err
	}
	if fi.IsDir() {
		return nil, nil, fmt.Errorf("%w: path is a directory", ErrInvalidPath)
	}
	mode := fi.Mode()
	// Reject FIFOs, sockets, char/block devices so reads cannot hang on /dev/zero or named pipes.
	if mode&(os.ModeNamedPipe|os.ModeSocket|os.ModeDevice|os.ModeCharDevice) != 0 {
		return nil, nil, fmt.Errorf("%w: special device or pipe is not readable", ErrInvalidPath)
	}
	f, err := os.Open(cleaned)
	if err != nil {
		return nil, nil, err
	}
	return f, fi, nil
}

// Read returns a bounded chunk (when Offset is set) or tail (by tail_lines) of a file.
func (r *Reader) Read(req proto.FSReadRequest) (*proto.FSReadResult, error) {
	f, fi, err := r.openSafeFile(req.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	maxBytes := clampMaxBytes(req.MaxBytes)
	size := fi.Size()

	// Tail mode when TailLines > 0, or when Offset is omitted on a file larger than maxBytes.
	if req.TailLines > 0 || (req.Offset == nil && size > int64(maxBytes)) {
		tailLines := req.TailLines
		if tailLines <= 0 {
			tailLines = defaultTailLines
		}
		return readTail(f, req.Path, size, tailLines, maxBytes)
	}

	var offset int64
	if req.Offset != nil && *req.Offset > 0 {
		offset = *req.Offset
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, fmt.Errorf("fsread: seek %d: %w", offset, err)
		}
	}

	// Read at most maxBytes+1 so we know whether additional content remains.
	buf := make([]byte, maxBytes+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("fsread: read: %w", err)
	}

	truncated := n > maxBytes
	if truncated {
		n = maxBytes
	}

	return &proto.FSReadResult{
		Path:       req.Path,
		Content:    string(buf[:n]),
		Offset:     offset,
		BytesRead:  n,
		FileSize:   size,
		Truncated:  truncated,
		NextOffset: offset + int64(n),
	}, nil
}

func readTail(f *os.File, filePath string, size int64, tailLines, maxBytes int) (*proto.FSReadResult, error) {
	start := size - int64(maxBytes)
	if start < 0 {
		start = 0
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, fmt.Errorf("fsread: seek tail: %w", err)
		}
	}

	buf := make([]byte, maxBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("fsread: read tail: %w", err)
	}
	data := buf[:n]

	// Trim to last tailLines lines.
	linesFound := 0
	cutIdx := 0
	for i := len(data) - 1; i >= 0; i-- {
		if data[i] == '\n' {
			if i == len(data)-1 {
				continue
			}
			linesFound++
			if linesFound == tailLines {
				cutIdx = i + 1
				break
			}
		}
	}

	content := data[cutIdx:]
	actualOffset := start + int64(cutIdx)
	return &proto.FSReadResult{
		Path:       filePath,
		Content:    string(content),
		Offset:     actualOffset,
		BytesRead:  len(content),
		FileSize:   size,
		Truncated:  actualOffset > 0,
		NextOffset: actualOffset + int64(len(content)),
	}, nil
}

// Grep streams a file line-by-line and returns bounded regex matches.
func (r *Reader) Grep(ctx context.Context, req proto.FSGrepRequest) (*proto.FSGrepResult, error) {
	if req.Pattern == "" {
		return nil, fmt.Errorf("%w: empty pattern", ErrInvalidPath)
	}
	re, err := regexp.Compile(req.Pattern)
	if err != nil {
		return nil, fmt.Errorf("fsread: compile regex: %w", err)
	}

	f, _, err := r.openSafeFile(req.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	maxMatches := req.MaxMatches
	if maxMatches <= 0 {
		maxMatches = defaultMaxMatches
	}
	if maxMatches > hardMaxMatches {
		maxMatches = hardMaxMatches
	}
	maxBytes := clampMaxBytes(req.MaxBytes)

	reader := bufio.NewReaderSize(io.LimitReader(f, maxScanBytes+1), maxScanLineBytes+2)
	var matches []proto.GrepMatch
	totalBytes, scanned, lineNum := 0, 0, 0
	truncated, limited, continuing := false, false, false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line, err := reader.ReadSlice('\n')
		if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
			return nil, fmt.Errorf("fsread: scan line %d: %w", lineNum+1, err)
		}
		if len(line) == 0 {
			break
		}
		scanned += len(line)
		if scanned > maxScanBytes {
			limited = true
			break
		}
		// Drain oversized lines without copying or treating fragments as new lines.
		skip := continuing
		continuing = err == bufio.ErrBufferFull
		if skip {
			continue
		}
		lineNum++
		line = bytes.TrimRight(line, "\r\n")
		if len(line) > maxScanLineBytes || continuing {
			limited = true
			line = line[:min(len(line), maxScanLineBytes)]
		}
		if !re.Match(line) {
			continue
		}
		if totalBytes+len(line) > maxBytes {
			truncated = true
			break
		}
		totalBytes += len(line)
		matches = append(matches, proto.GrepMatch{LineNumber: lineNum, Line: string(line)})
		if len(matches) == maxMatches || totalBytes == maxBytes {
			_, err = reader.Peek(1)
			if err != nil && err != io.EOF {
				return nil, err
			}
			truncated = err == nil
			break
		}
	}
	return &proto.FSGrepResult{
		Path:        req.Path,
		Matches:     matches,
		Truncated:   truncated || limited,
		ScanLimited: limited,
	}, nil
}
