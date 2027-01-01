package proto

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	MaxFileTransferBytes = 100_000_000
	PartSize             = 8_000_000
	FileTransferVersion  = 3
	MethodFSUpload       = "fs.upload"
	MethodFSDownload     = "fs.download"
	BlockSize            = 256 * 1024
	TransferIdle         = 90 * time.Second
	TransferLifetime     = time.Hour
	ReceiptTTL           = 5 * time.Minute
)

var ErrDigest = errors.New("file SHA-256 mismatch")
var ErrConflict = errors.New("transfer conflict")
var ErrBusy = errors.New("transfer capacity exhausted")

type FileRequest struct {
	ID        string `json:"id"`
	Op        string `json:"op"`
	Path      string `json:"path"`
	Size      int    `json:"size"`
	SHA256    string `json:"sha256,omitempty"`
	Overwrite bool   `json:"overwrite,omitempty"`
	Index     int    `json:"index,omitempty"`
	PartSHA   string `json:"part_sha256,omitempty"`
	Offset    int    `json:"offset,omitempty"`
	Length    int    `json:"length,omitempty"`
	// Exchange runs on the Hub after the Agent accepts a data stream.
	Exchange func(io.ReadWriter, FileResult) error `json:"-"`
}
type FileResult struct {
	Size       int    `json:"size"`
	SHA256     string `json:"sha256,omitempty"`
	Parts      []int  `json:"parts,omitempty"`
	Published  bool   `json:"published,omitempty"`
	Durability string `json:"durability,omitempty"`
}
type Ticket struct {
	Path      string `json:"path"`
	SHA256    string `json:"sha256,omitempty"`
	Overwrite bool   `json:"overwrite,omitempty"`
	ID        string `json:"transfer_id"`
	URL       string `json:"url"`
	Token     string `json:"transfer_token"`
	Method    string `json:"method"`
	Mode      string `json:"mode"`
	Expires   int    `json:"expires_in"`
	MaxBytes  int    `json:"max_bytes"`
	PartSize  int    `json:"part_size"`
	Parallel  int    `json:"max_parallel"`
}

func RandomID() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func FileSHA256(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func ValidDigest(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == sha256.Size && hex.EncodeToString(b) == s
}
func PartCount(size int) int { return (size + PartSize - 1) / PartSize }
func PartLength(size, index int) int {
	if index < 0 || index >= PartCount(size) {
		return 0
	}
	return min(PartSize, size-index*PartSize)
}
func ValidSize(n int) bool { return n >= 0 && n <= MaxFileTransferBytes }

// Each block represents exactly min(BlockSize, remaining) original bytes.
// A shorter wire length denotes a single gzip member. No unbounded decompression.
func SendFile(w io.Writer, r io.Reader, n int) (string, error) {
	if !ValidSize(n) {
		return "", ErrFrameTooLarge
	}
	h := sha256.New()
	buf := make([]byte, BlockSize)
	var packed bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&packed, gzip.BestSpeed)
	for n > 0 {
		b := buf[:min(n, len(buf))]
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		h.Write(b)
		n -= len(b)
		packed.Reset()
		gz.Reset(&packed)
		if _, err := gz.Write(b); err != nil {
			return "", err
		}
		if err := gz.Close(); err != nil {
			return "", err
		}
		if packed.Len() < len(b) {
			b = packed.Bytes()
		}
		if err := binary.Write(w, binary.BigEndian, uint32(len(b))); err != nil {
			return "", err
		}
		if k, err := w.Write(b); err != nil {
			return "", err
		} else if k != len(b) {
			return "", io.ErrShortWrite
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func ReceiveFile(w io.Writer, r io.Reader, n int) (string, error) {
	if !ValidSize(n) {
		return "", ErrFrameTooLarge
	}
	h := sha256.New()
	out := io.MultiWriter(w, h)
	buf := make([]byte, BlockSize)
	for n > 0 {
		var length uint32
		if err := binary.Read(r, binary.BigEndian, &length); err != nil {
			return "", err
		}
		want := min(n, len(buf))
		n -= want
		if length == 0 || int(length) > want {
			return "", ErrFrameTooLarge
		}
		b := buf[:length]
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		if len(b) == want {
			if _, err := out.Write(b); err != nil {
				return "", err
			}
			continue
		}
		src := bytes.NewReader(b)
		gz, err := gzip.NewReader(src)
		if err != nil {
			return "", err
		}
		gz.Multistream(false)
		k, err := io.CopyN(out, gz, int64(want))
		if err != nil {
			return "", err
		}
		var extra [1]byte
		if m, e := gz.Read(extra[:]); m != 0 || e != io.EOF || k != int64(want) || src.Len() != 0 {
			return "", errors.New("invalid compressed block")
		}
		if err := gz.Close(); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
