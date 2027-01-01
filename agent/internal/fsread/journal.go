package fsread

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/revmcp/revmcp/proto"
)

type journal struct{ dir *os.File }
type identity struct {
	Device, Inode uint64
	Owner         uint32
}
type record struct {
	Parent, Name    string
	Directory, File identity
}
type stage struct {
	record
	parent *os.File
	log    *journal
}

func identify(st os.FileInfo) identity {
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		panic("missing Linux file identity")
	}
	return identity{s.Dev, s.Ino, s.Uid}
}

func openJournal(dir string, r *Reader) (*journal, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
		return nil, ErrInvalidPath
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	d, err := openTransferParent(filepath.Join(dir, "state"))
	if err != nil {
		return nil, err
	}
	st, err := d.Stat()
	if err != nil || st.Mode().Perm() != 0700 || int(identify(st).Owner) != os.Geteuid() {
		_ = d.Close()
		return nil, ErrPathDenied
	}
	if err = syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = d.Close()
		return nil, err
	}
	j := &journal{dir: d}
	names, err := d.Readdirnames(-1)
	if err != nil {
		_ = d.Close()
		return nil, err
	}
	for _, name := range names {
		if !strings.HasPrefix(name, ".revmcp-upload-") {
			continue
		}
		if err := j.recoverRecord(name, r); err != nil {
			slog.Warn("upload journal entry needs manual inspection")
		}
	}
	return j, nil
}

func (j *journal) path(name string) string { return filepath.Join(descriptorPath(j.dir), name) }
func (j *journal) forget(name string) error {
	if e := os.Remove(j.path(name)); e != nil {
		return e
	}
	return j.dir.Sync()
}
func (j *journal) recoverRecord(name string, r *Reader) error {
	f, e := os.OpenFile(j.path(name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	defer func() { _ = f.Close() }()
	var v record
	if e = json.NewDecoder(io.LimitReader(f, 16384)).Decode(&v); e != nil || v.Name != name || !filepath.IsAbs(v.Parent) || filepath.Clean(v.Parent) != v.Parent {
		return ErrInvalidPath
	}
	path := filepath.Join(v.Parent, name)
	if e = r.checkPathPolicyForCleanup(path); e != nil {
		return e
	}
	d, e := openTransferParent(path)
	if e != nil {
		return e
	}
	defer func() { _ = d.Close() }()
	st, e := d.Stat()
	if e != nil || identify(st) != v.Directory {
		return ErrPathDenied
	}
	tmp := filepath.Join(descriptorPath(d), name)
	info, e := os.Lstat(tmp)
	if errors.Is(e, os.ErrNotExist) {
		return j.forget(name)
	}
	if e != nil || st.Mode().Perm()&0022 != 0 || !info.Mode().IsRegular() || identify(info) != v.File || int(v.File.Owner) != os.Geteuid() {
		return ErrPathDenied
	}
	if e = os.Remove(tmp); e != nil {
		return e
	}
	if e = d.Sync(); e != nil {
		return e
	}
	return j.forget(name)
}
func (r *Reader) checkPathPolicyForCleanup(path string) error {
	for _, deny := range r.denyPatterns {
		if matchPathPattern(deny, path) {
			return ErrPathDenied
		}
	}
	return nil
}

func (j *journal) create(f proto.FileRequest) (*stage, *os.File, error) {
	parent, e := openTransferParent(f.Path)
	if e != nil {
		return nil, nil, e
	}
	ok := false
	defer func() {
		if !ok {
			_ = parent.Close()
		}
	}()
	if e = checkUploadDestination(filepath.Join(descriptorPath(parent), filepath.Base(f.Path)), f.Overwrite); e != nil {
		return nil, nil, e
	}
	st, e := parent.Stat()
	if e != nil {
		return nil, nil, e
	}
	s := &stage{parent: parent, log: j, record: record{Parent: filepath.Dir(f.Path), Directory: identify(st), Name: ".revmcp-upload-" + proto.RandomID()}}
	reg, e := os.OpenFile(j.path(s.Name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return nil, nil, e
	}
	defer func() { _ = reg.Close() }()
	save := func() error {
		if _, err := reg.Seek(0, 0); err != nil {
			return err
		}
		if err := json.NewEncoder(reg).Encode(s.record); err != nil {
			return err
		}
		return reg.Sync()
	}
	if e = save(); e == nil {
		e = j.dir.Sync()
	}
	if e != nil {
		return nil, nil, e
	}
	file, e := os.OpenFile(s.temp(), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		_ = j.forget(s.Name)
		return nil, nil, e
	}
	info, e := file.Stat()
	if e == nil {
		s.File = identify(info)
		e = save()
	}
	if e != nil {
		_ = file.Close()
		_ = os.Remove(s.temp())
		return nil, nil, e
	}
	ok = true
	return s, file, nil
}
func (s *stage) temp() string { return filepath.Join(descriptorPath(s.parent), s.Name) }
func (s *stage) cleanup() {
	defer func() { _ = s.parent.Close() }()
	info, e := os.Lstat(s.temp())
	if e == nil {
		if identify(info) != s.File {
			e = ErrPathDenied
		} else {
			e = os.Remove(s.temp())
		}
	}
	if (e != nil && !errors.Is(e, os.ErrNotExist)) || s.parent.Sync() != nil || s.log.forget(s.Name) != nil {
		slog.Warn("upload cleanup pending")
	}
}
func (s *stage) publish(ctx context.Context, f proto.FileRequest) (out proto.FileResult, err error) {
	dst := filepath.Join(descriptorPath(s.parent), filepath.Base(f.Path))
	if err = checkUploadDestination(dst, f.Overwrite); err != nil {
		return out, err
	}
	info, e := os.Lstat(s.temp())
	if e != nil || identify(info) != s.File || info.Size() != int64(f.Size) {
		return out, proto.ErrConflict
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if f.Overwrite {
		err = os.Rename(s.temp(), dst)
	} else {
		err = os.Link(s.temp(), dst)
	}
	if err != nil {
		return out, err
	}
	out = proto.FileResult{Size: f.Size, SHA256: f.SHA256, Published: true}
	if s.parent.Sync() != nil {
		out.Durability = "unknown"
	}
	return out, nil
}
