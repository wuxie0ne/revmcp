package fsread

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/revmcp/revmcp/proto"
)

func TestTransferPathBoundaries(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	dir, outside := t.TempDir(), t.TempDir()
	data := []byte("test content")
	existing := filepath.Join(outside, "existing")
	if err := os.WriteFile(existing, data, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "symlink")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	reader := NewReader(Policy{AllowPaths: []string{dir}, DenyPaths: []string{filepath.Join(dir, "denied")}})
	if _, err := reader.openDownload(existing); !errors.Is(err, ErrPathDenied) {
		t.Fatalf("download outside allowed paths: %v", err)
	}
	for _, path := range []string{fifo, link, filepath.Join(link, "existing")} {
		if _, err := reader.openDownload(path); err == nil {
			t.Errorf("download unexpectedly permitted: %s", path)
		}
	}
	transfers, err := NewTransfers(ctx, reader, filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	upload := func(ctx context.Context, path string, overwrite bool) error {
		f := proto.FileRequest{ID: proto.RandomID(), Op: "put", Path: path, Size: len(data), SHA256: proto.FileSHA256(data), Overwrite: overwrite}
		raw, _ := json.Marshal(f)
		var w bytes.Buffer
		_, _ = proto.SendFile(&w, bytes.NewReader(data), len(data))
		_ = proto.WriteFrame(&w, f.SHA256)
		_, e := transfers.Handle(ctx, proto.Request{Method: proto.MethodFSUpload, Params: raw, Stream: &w, Watch: func() {}})
		return e
	}
	for _, path := range []string{fifo, link, filepath.Join(link, "existing"), filepath.Join(dir, "denied")} {
		if err := upload(ctx, path, true); err == nil {
			t.Fatal("accepted forbidden path")
		}
	}
	if err := upload(ctx, existing, true); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "new-file")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := upload(cancelled, dest, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled upload created the destination: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("cancelled upload left staging files: %v %v", entries, err)
	}
}

func TestOrphanRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "state")
	r := NewReader(Policy{})
	j, err := openJournal(state, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := openJournal(state, r); e == nil {
		t.Fatal("second owner accepted")
	}
	var names []string
	for i := 0; i < 2; i++ {
		st, f, e := j.create(proto.FileRequest{Path: filepath.Join(dir, "dst")})
		if e != nil {
			t.Fatal(e)
		}
		if _, e := f.WriteString("unfinished"); e != nil {
			t.Fatal(e)
		}
		filename := f.Name()
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
		if i == 1 {
			if e = os.Rename(filename, filepath.Join(dir, "moved")); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filename, []byte("user data"), 0600); e != nil {
				t.Fatal(e)
			}
		}
		names = append(names, filepath.Join(dir, st.Name))
		if e = st.parent.Close(); e != nil {
			t.Fatal(e)
		}
	}
	if e := j.dir.Close(); e != nil {
		t.Fatal(e)
	}
	j, err = openJournal(state, r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = j.dir.Close() }()
	if _, e := os.Stat(names[0]); !os.IsNotExist(e) {
		t.Fatal("orphan not reclaimed")
	}
	if data, e := os.ReadFile(names[1]); e != nil || string(data) != "user data" {
		t.Fatal("unrelated file removed")
	}
}

func TestMissingCommitNeverPublishes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	tr, err := NewTransfers(ctx, NewReader(Policy{}), filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("short transfer")
	f := proto.FileRequest{Path: filepath.Join(dir, "dst"), ID: proto.RandomID(), SHA256: proto.FileSHA256(data), Size: len(data), Op: "put"}
	raw, _ := json.Marshal(f)
	var input, output bytes.Buffer
	_, _ = proto.SendFile(&input, bytes.NewReader(data), len(data))
	stream := struct {
		io.Reader
		io.Writer
	}{&input, &output}
	if _, e := tr.Handle(ctx, proto.Request{Method: proto.MethodFSUpload, Params: raw, Stream: stream, Watch: func() {}}); e == nil {
		t.Fatal("accepted missing commit")
	}
	if names, _ := os.ReadDir(dir); len(names) != 1 {
		t.Fatal("unexpected file after missing commit")
	}
}
