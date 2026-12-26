package container

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

const worldHostTimeout = 3 * time.Second

// WorldHostProblem says what keeps https://<host>/ from opening a new world's
// pages: no DNS record, no valid certificate, or no answer from this machine.
// It is empty for a host that works, for a folder below a world, and for an
// instance that gives worlds no host. /pub/<world>/ serves the world without one.
func WorldHostProblem(ctx context.Context, folder, host string) string {
	if host == "" || strings.Contains(folder, "/") {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, worldHostTimeout)
	defer cancel()
	return tlsProblem(ctx, host, net.JoinHostPort(host, "443"))
}

func tlsProblem(ctx context.Context, host, addr string) string {
	dialer := tls.Dialer{Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err == nil {
		// The handshake is the whole check.
		_ = conn.Close()
		return ""
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok && dns.IsNotFound {
		return fmt.Sprintf("%s has no DNS record", host)
	}
	if cert, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return fmt.Sprintf("%s has no valid certificate: %v", host, cmp.Or(cert.Err, err))
	}
	return fmt.Sprintf("%s could not be checked from this machine: %v", host, err)
}
