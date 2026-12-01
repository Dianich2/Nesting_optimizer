# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
FROM golang:1.25.7-bookworm@sha256:564e366a28ad1d70f460a2b97d1d299a562f08707eb0ecb24b659e5bd6c108e1 AS builder
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download && go mod verify
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -o /out/api ./cmd/api && \
    go build -trimpath -o /out/healthcheck ./cmd/healthcheck && \
    go build -trimpath -o /out/migrate ./cmd/migrate

# Goose v3.29.0 itself requires Go 1.26; the application remains on go.mod's 1.25.7.
FROM golang:1.26.2-bookworm@sha256:47ce5636e9936b2c5cbf708925578ef386b4f8872aec74a67bd13a627d242b19 AS goose-builder
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOBIN=/out
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go install -tags='no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb' \
    github.com/pressly/goose/v3/cmd/goose@v3.29.0

FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f AS runtime-base
RUN addgroup -S -g 65532 nesting && adduser -S -D -H -u 65532 -G nesting nesting
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
WORKDIR /app
USER 65532:65532

FROM runtime-base AS migrations
COPY --from=goose-builder /out/goose /usr/local/bin/goose
COPY --from=builder /out/migrate /app/migrate
COPY migrations /app/migrations
ENTRYPOINT ["/app/migrate"]
CMD ["check"]

FROM runtime-base AS runtime
COPY --from=builder /out/api /app/api
COPY --from=builder /out/healthcheck /app/healthcheck
EXPOSE 8082
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD ["/app/healthcheck"]
ENTRYPOINT ["/app/api"]
