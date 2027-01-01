package policy

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/revmcp/revmcp/hub/internal/channel"
)

// AuditEntry represents one structured JSONL audit log line emitted for every tools/call.
type AuditEntry struct {
	ChannelID    string         `json:"channel_id,omitempty"`
	Timestamp    time.Time      `json:"ts"`
	TraceID      string         `json:"trace_id"`
	User         string         `json:"user"`
	TargetID     string         `json:"target_id,omitempty"`
	Tool         string         `json:"tool"`
	ArgsRedacted map[string]any `json:"args_redacted,omitempty"`
	Decision     string         `json:"decision"` // "allow" | "deny"
	Reason       string         `json:"reason,omitempty"`
	ExitCode     *int           `json:"exit_code,omitempty"`
	DurationMS   int64          `json:"duration_ms"`
	Truncated    bool           `json:"truncated,omitempty"`
}

// AuditLogger writes thread-safe JSONL audit records.
type AuditLogger struct {
	mu     sync.Mutex
	w      io.Writer
	closer io.Closer
}

// NewAuditLogger opens a JSONL audit sink (file path or "-" for os.Stderr).
func NewAuditLogger(path string) (*AuditLogger, error) {
	if path == "" || path == "-" {
		return &AuditLogger{w: os.Stderr}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("audit: create parent dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("audit: open %q: %w", path, err)
	}
	return &AuditLogger{w: f, closer: f}, nil
}

// NewAuditLoggerWithWriter creates an AuditLogger writing to an arbitrary io.Writer (useful for tests).
func NewAuditLoggerWithWriter(w io.Writer) *AuditLogger {
	return &AuditLogger{w: w}
}

// Log writes a single redacted JSONL audit entry.
func (a *AuditLogger) Log(entry AuditEntry) (err error) {
	defer func() {
		if err != nil {
			slog.Error("audit write failed", "trace_id", entry.TraceID)
		}
	}()
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}
	if entry.TargetID != "" && !channel.ValidName(entry.TargetID) {
		entry.TargetID = "[REDACTED]"
	}
	if entry.ArgsRedacted != nil {
		entry.ArgsRedacted = RedactMap(entry.ArgsRedacted)
	}

	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	a.mu.Lock()
	defer a.mu.Unlock()
	n, err := a.w.Write(line)
	if err == nil && n != len(line) {
		return io.ErrShortWrite
	}
	return err
}

// Close closes the underlying audit file if owned by the logger.
func (a *AuditLogger) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closer != nil {
		return a.closer.Close()
	}
	return nil
}

// RedactMap retains only known operational metadata. Free-form text can
// contain credentials even in denied calls or in unexpected argument keys.
func RedactMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = "[REDACTED]"
		switch k {
		case "offset", "tail_lines", "max_bytes", "max_matches", "limit", "timeout_sec", "size", "wire_size", "matched", "failed", "self_destruct", "overwrite":
			switch v.(type) {
			case int, int64, *int64, bool, nil:
				out[k] = v
			}
		case "action", "kind", "encoding":
			switch v {
			case "get", "head", "range", "put", "init", "part", "status", "complete", "cancel", "open", "run", "close", "upload", "download", "agent", "mcp", "identity", "gzip":
				out[k] = v
			}
		case "grant":
			if grant, ok := v.(*channel.ExecutionGrant); ok {
				out[k] = grant
			}
		case "view":
			switch v {
			case "system", "processes", "ports":
				out[k] = v
			}
		case "channel":
			if name, ok := v.(string); ok && channel.ValidName(name) {
				out[k] = name
			}
		}
	}
	return out
}
