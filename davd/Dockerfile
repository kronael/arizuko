# davd: WebDAV daemon. sigoden/dufs is distroless (no shell), so alpine
# wraps it for busybox nc, which runs the healthcheck as a TCP connect.
FROM sigoden/dufs:latest AS dufs
FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=dufs /bin/dufs /usr/local/bin/dufs
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD nc -z 127.0.0.1 8080 || exit 1
ENTRYPOINT ["/usr/local/bin/dufs"]
