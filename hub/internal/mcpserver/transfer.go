package mcpserver

import (
	"context"
	"fmt"
	"path"
	"sync"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	hubauth "github.com/revmcp/revmcp/hub/internal/auth"
	"github.com/revmcp/revmcp/hub/internal/policy"
	"github.com/revmcp/revmcp/proto"
)

const ticketTTL = 5 * time.Minute

type transferTable struct {
	sync.Mutex
	jobs map[string]*transfer
}
type transfer struct {
	info                              *sdkauth.TokenInfo
	current                           func() bool
	target, method, mode              string
	instance                          time.Time
	request                           proto.FileRequest
	token                             string
	expires, deadline, last, finished time.Time
	used, canceled                    bool
	active                            map[string]context.CancelFunc
	result                            proto.FileResult
}
type DownloadInput struct {
	ID   string `json:"transfer_id,omitempty" jsonschema:"Renew only. Omit other file parameters."`
	Path string `json:"path,omitempty" jsonschema:"Absolute remote path unless renewing"`
	Mode string `json:"mode,omitempty" jsonschema:"single (default) or resumable"`
}
type UploadInput struct {
	DownloadInput
	Size      *int   `json:"size,omitempty" jsonschema:"Required original byte count unless renewing"`
	SHA256    string `json:"sha256,omitempty" jsonschema:"Required lowercase source digest unless renewing"`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"Explicitly replace an existing regular file"`
}
type TargetDownloadInput struct {
	TargetID string `json:"target_id"`
	DownloadInput
}
type TargetUploadInput struct {
	TargetID string `json:"target_id"`
	UploadInput
}

func (g *Gateway) registerTransferTools(srv *mcp.Server, target string) {
	const common = " Max 100 MB. Use local HTTP against this Hub only, Authorization: Bearer {transfer_token}. Keep bytes out of MCP. Use Web if unreachable."
	download := &mcp.Tool{Name: "prepare_download", Description: "GET to a temporary file. Verify length and SHA-256 via GET {url}/status. Resumable: HEAD then Range with If-Match, verify SHA-256 ETag." + common, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: ptrBool(false)}}
	upload := &mcp.Tool{Name: "prepare_upload", Description: "PUT with Content-Length (full mode, exec:full or exec:session). Resumable: POST {url}/parts, PUT {url}/parts/{index} with X-Part-SHA256, POST {url}/complete." + common, Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrBool(true)}}
	if target != "" {
		mcp.AddTool(srv, download, func(_ context.Context, req *mcp.CallToolRequest, in DownloadInput) (*mcp.CallToolResult, proto.Ticket, error) {
			out, e := g.prepare(req, target, UploadInput{DownloadInput: in}, false)
			return nil, out, e
		})
		mcp.AddTool(srv, upload, func(_ context.Context, req *mcp.CallToolRequest, in UploadInput) (*mcp.CallToolResult, proto.Ticket, error) {
			out, e := g.prepare(req, target, in, true)
			return nil, out, e
		})
		return
	}
	mcp.AddTool(srv, download, func(_ context.Context, req *mcp.CallToolRequest, in TargetDownloadInput) (*mcp.CallToolResult, proto.Ticket, error) {
		out, e := g.prepare(req, in.TargetID, UploadInput{DownloadInput: in.DownloadInput}, false)
		return nil, out, e
	})
	mcp.AddTool(srv, upload, func(_ context.Context, req *mcp.CallToolRequest, in TargetUploadInput) (*mcp.CallToolResult, proto.Ticket, error) {
		out, e := g.prepare(req, in.TargetID, in.UploadInput, true)
		return nil, out, e
	})
}
func ticketExpiry(now, expiry time.Time) time.Time {
	limit := now.Add(ticketTTL)
	if !expiry.IsZero() && expiry.Before(limit) {
		return expiry
	}
	return limit
}

func (g *Gateway) prepare(req *mcp.CallToolRequest, target string, in UploadInput, upload bool) (out proto.Ticket, err error) {
	now := time.Now()
	method, scope, name, verb := proto.MethodFSDownload, policy.ScopeRead, "prepare_download", "GET"
	if upload {
		method, scope, name, verb = proto.MethodFSUpload, "", "prepare_upload", "PUT"
	}
	info, id, err := authorizeTarget(req, target, scope, method)
	defer func() {
		decision, reason := "allow", ""
		if err != nil {
			decision, reason = "deny", err.Error()
		}
		g.auditCall(newTraceID(), info, id, name, map[string]any{"overwrite": in.Overwrite}, decision, reason, nil, time.Since(now), false)
	}()
	if err != nil {
		return out, err
	}
	if err = g.checkRateLimit(info, id); err != nil {
		return out, err
	}
	channel := hubauth.ChannelID(info)
	entry, ok := g.registry.GetIn(channel, id)
	if !ok {
		return out, fmt.Errorf("target %q is offline", id)
	}
	if err = checkConnection(req, entry, method, info.Scopes); err != nil {
		return out, err
	}
	current := hubauth.CurrentGrant(tokenInfo(req), target, channel, upload)
	if current == nil || !current() {
		return out, fmt.Errorf("inactive credential")
	}
	exp := ticketExpiry(now, info.Expiration)
	if !exp.After(now) {
		return out, fmt.Errorf("credential expired")
	}
	table := &g.transfers
	table.Lock()
	defer table.Unlock()
	if table.jobs == nil {
		table.jobs = map[string]*transfer{}
	}
	for k, t := range table.jobs {
		if len(t.active) == 0 && t.stale(now) {
			delete(table.jobs, k)
		}
	}
	t := table.jobs[in.ID]
	if in.ID != "" {
		if in.Path != "" || in.Size != nil || in.SHA256 != "" || in.Mode != "" || in.Overwrite {
			return out, fmt.Errorf("omit file parameters when renewing a ticket")
		}
		if t == nil || !t.current() || t.canceled || t.target != id || t.method != method ||
			t.info.UserID != info.UserID || hubauth.ChannelID(t.info) != channel || !t.instance.Equal(entry.Info.StartedAt) {
			return out, fmt.Errorf("invalid transfer renewal")
		}
	} else {
		if !path.IsAbs(in.Path) || path.Clean(in.Path) != in.Path || in.Path == "/" || len(in.Path) > 4096 {
			return out, fmt.Errorf("expected an absolute file path")
		}
		if in.Mode == "" {
			in.Mode = "single"
		}
		if in.Mode != "single" && in.Mode != "resumable" {
			return out, fmt.Errorf("expected single or resumable")
		}
		f := proto.FileRequest{ID: proto.RandomID(), Path: in.Path, SHA256: in.SHA256, Overwrite: in.Overwrite}
		if upload {
			if in.Size == nil || !proto.ValidSize(*in.Size) || !proto.ValidDigest(in.SHA256) {
				return out, fmt.Errorf("upload requires size 0..100000000 and lowercase sha256")
			}
			f.Size = *in.Size
		}
		if len(table.jobs) >= 4096 {
			return out, proto.ErrBusy
		}
		t = &transfer{target: id, method: method, mode: in.Mode, instance: entry.Info.StartedAt, request: f, last: now, active: map[string]context.CancelFunc{}}
		table.jobs[f.ID] = t
	}
	t.info, t.current, t.token, t.expires = info, current, proto.RandomID(), exp
	parallel := 1
	if t.mode == "resumable" {
		parallel = 4
	}
	return proto.Ticket{
		Path: t.request.Path, SHA256: t.request.SHA256, Overwrite: t.request.Overwrite,
		ID: t.request.ID, Token: t.token, URL: "/transfer/" + t.request.ID,
		Mode: t.mode, Method: verb, Expires: int(exp.Sub(now).Seconds()),
		MaxBytes: proto.MaxFileTransferBytes, PartSize: proto.PartSize, Parallel: parallel,
	}, nil
}
func (t *transfer) stale(now time.Time) bool {
	if !t.finished.IsZero() {
		return now.Sub(t.finished) >= proto.ReceiptTTL
	}
	return len(t.active) == 0 && now.Sub(t.last) >= 15*time.Minute || !t.deadline.IsZero() && !now.Before(t.deadline)
}
func checkTransferAgent(method string, info proto.AgentInfo) error {
	switch method {
	case proto.MethodFSUpload:
		if !info.Mode.Allows(proto.ModeFull) {
			return fmt.Errorf("file upload requires full Agent mode")
		}
	case proto.MethodFSDownload:
		if !info.Mode.Allows(proto.ModeReadOnly) {
			return fmt.Errorf("file download requires readonly Agent mode or higher")
		}
	default:
		return nil
	}
	if info.FileTransferVersion != proto.FileTransferVersion {
		return fmt.Errorf("target %q needs an Agent with file transfer protocol version %d", info.TargetID, proto.FileTransferVersion)
	}
	return nil
}
