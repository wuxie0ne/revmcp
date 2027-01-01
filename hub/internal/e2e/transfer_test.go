package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/revmcp/revmcp/proto"
)

func checkFileTransfer(t *testing.T, endpoint, bearer, readOnlyBearer, dir string, audit *syncBuffer) {
	path := filepath.Join(dir, "deployment.bin")
	prepare := func(token, action string, args map[string]any, reject string) proto.Ticket {
		t.Helper()
		url := endpoint + "/mcp/e2e-node-01"
		if action == "download" {
			args["target_id"] = "e2e-node-01"
			url = endpoint + "/mcp"
		}
		_, body := mcpCall(t, context.Background(), url, token, map[string]any{"jsonrpc": "2.0", "method": "tools/call", "id": 1, "params": map[string]any{"name": "prepare_" + action, "arguments": args}})
		if reject != "" {
			if !strings.Contains(body, reject) {
				t.Fatalf("missing %s: %.200s", reject, body)
			}
			return proto.Ticket{}
		}
		var reply struct {
			Result struct{ StructuredContent proto.Ticket }
		}
		if e := json.Unmarshal([]byte(body), &reply); e != nil || reply.Result.StructuredContent.Token == "" {
			t.Fatalf("preparing %s: %.200s", action, body)
		}
		return reply.Result.StructuredContent
	}
	call := func(ticket proto.Ticket, method, suffix string, data []byte, status int, headers ...string) []byte {
		t.Helper()
		r, e := http.NewRequest(method, endpoint+ticket.URL+suffix, bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Authorization", "Bearer "+ticket.Token)
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		resp, e := http.DefaultClient.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = resp.Body.Close() }()
		b, e := io.ReadAll(resp.Body)
		if e != nil || resp.StatusCode != status {
			t.Fatalf("%s %s: got %d want %d, %v", method, suffix, resp.StatusCode, status, e)
		}
		return b
	}
	data := bytes.Repeat([]byte("file-marker-"), 700000)
	sum := proto.FileSHA256(data)
	args := map[string]any{"path": path, "size": len(data), "sha256": sum}
	prepare(readOnlyBearer, "upload", args, "requires exec:full")
	bad := prepare(bearer, "upload", args, "")
	call(bad, "PUT", "", nil, 400)
	call(bad, "PUT", "", make([]byte, len(data)), 422)
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("bad digest published")
	}
	ticket := prepare(bearer, "upload", args, "")
	call(ticket, "PUT", "", data, 201)
	call(ticket, "PUT", "", data, 409)
	call(prepare(bearer, "upload", args, ""), "PUT", "", data, 409)
	d := prepare(bearer, "download", map[string]any{"path": path}, "")
	if !bytes.Equal(data, call(d, "GET", "", nil, 200)) || !bytes.Contains(call(d, "GET", "/status", nil, 200), []byte(sum)) {
		t.Fatal("download mismatch")
	}
	args["mode"] = "resumable"
	args["overwrite"] = true
	u := prepare(bearer, "upload", args, "")
	call(u, "POST", "/parts", nil, 200)
	for _, index := range []int{1, 1, 0} {
		part := data[index*proto.PartSize : index*proto.PartSize+proto.PartLength(len(data), index)]
		call(u, "PUT", fmt.Sprintf("/parts/%d", index), part, 200, "X-Part-SHA256", proto.FileSHA256(part))
		if index == 1 {
			call(u, "POST", "/complete", nil, 409)
			old := u
			u = prepare(bearer, "upload", map[string]any{"transfer_id": u.ID}, "")
			call(old, "GET", "/status", nil, 401)
			call(u, "GET", "/status", nil, 200)
		}
	}
	call(u, "POST", "/complete", nil, 200)
	call(u, "POST", "/complete", nil, 200)
	d = prepare(bearer, "download", map[string]any{"path": path, "mode": "resumable"}, "")
	call(d, "HEAD", "", nil, 200)
	call(d, "GET", "", nil, 412, "Range", "bytes=1-9")
	part := call(d, "GET", "", nil, 206, "Range", "bytes=1-9", "If-Match", fmt.Sprintf("%q", sum))
	if !bytes.Equal(part, data[1:10]) {
		t.Fatal("range mismatch")
	}
	call(d, "GET", "", nil, 416, "Range", "bytes=99999999-", "If-Match", fmt.Sprintf("%q", sum))
	call(d, "DELETE", "", nil, 200)
	call(d, "HEAD", "", nil, 410)
	abandoned := prepare(bearer, "upload", args, "")
	call(abandoned, "POST", "/parts", nil, 200)
	call(abandoned, "DELETE", "", nil, 200)
	call(abandoned, "POST", "/complete", nil, 410)
	if entries, _ := filepath.Glob(filepath.Join(dir, ".revmcp-upload-*")); len(entries) != 0 {
		t.Fatal("abandoned staging file")
	}
	args["size"] = proto.MaxFileTransferBytes + 1
	prepare(bearer, "upload", args, "100000000")
	delete(args, "mode")
	args["size"] = 0
	args["sha256"] = proto.FileSHA256(nil)
	call(prepare(bearer, "upload", args, ""), "PUT", "", nil, 201)
	if st, e := os.Stat(path); e != nil || st.Size() != 0 {
		t.Fatal("empty overwrite failed")
	}
	if log := audit.String(); strings.Contains(log, ticket.Token) || strings.Contains(log, "file-marker-") {
		t.Fatal("audit leaked transfer")
	}
}
