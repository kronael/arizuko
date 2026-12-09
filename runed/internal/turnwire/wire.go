package turnwire

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/hashicorp/yamux"
)

const (
	Control byte = 1
	MCP     byte = 2
	Proxy   byte = 3

	Socket       = "/run/ipc/gated.sock"
	ProxyAddress = "127.0.0.1:3128"
	Launcher     = "/usr/local/libexec/turn-init"

	maxPacket  = 24 << 20
	MaxStreams = 32
)

type Mount struct {
	Path     string
	ReadOnly bool
}

type Frame struct {
	Kind   string
	Mounts []Mount
	Stdin  []byte
	Code   *int
	Error  string
}

func Config() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.AcceptBacklog = MaxStreams
	cfg.ConnectionWriteTimeout = 5 * time.Second
	cfg.StreamOpenTimeout = 5 * time.Second
	cfg.StreamCloseTimeout = 5 * time.Second
	cfg.LogOutput = io.Discard
	return cfg
}

func Write(w io.Writer, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(b) > maxPacket {
		return errors.New("turn frame too large")
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(b)))
	if _, err := w.Write(size[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func Read(r io.Reader, value any) error {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > maxPacket {
		return errors.New("invalid turn frame size")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, value)
}

func Open(session *yamux.Session, kind byte) (*yamux.Stream, error) {
	stream, err := session.OpenStream()
	if err != nil {
		return nil, err
	}
	if _, err := stream.Write([]byte{kind}); err != nil {
		_ = stream.Close()
		return nil, err
	}
	return stream, nil
}

func Kind(r io.Reader) (byte, error) {
	var b [1]byte
	_, err := io.ReadFull(r, b[:])
	return b[0], err
}

func Bridge(a, b io.ReadWriteCloser) {
	copyHalf := func(dst, src io.ReadWriteCloser) {
		if _, err := io.Copy(dst, src); err == nil {
			if half, ok := dst.(interface{ CloseWrite() error }); ok {
				_ = half.CloseWrite()
				return
			}
			if stream, ok := dst.(*yamux.Stream); ok {
				_ = stream.Close()
				return
			}
		}
		_ = dst.Close()
		_ = src.Close()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		copyHalf(a, b)
	}()
	copyHalf(b, a)
	<-done
	_ = a.Close()
	_ = b.Close()
}
