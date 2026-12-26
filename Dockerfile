FROM golang:1.26-alpine AS builder

ARG VERSION=dev

RUN apk --no-cache add git ca-certificates tzdata

WORKDIR /app

# Keep module downloads cached when only the source changes.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-w -s -extldflags=-static -X github.com/SigNoz/signoz-mcp-server/pkg/version.Version=${VERSION}" \
    -a -installsuffix cgo \
    -o signoz-mcp-server \
    ./cmd/server/

LABEL io.modelcontextprotocol.server.name="io.github.SigNoz/signoz-mcp-server"

FROM alpine:latest

RUN apk --no-cache add ca-certificates

RUN addgroup -g 1001 -S appgroup && \
    adduser -u 1001 -S appuser -G appgroup

WORKDIR /app

COPY --from=builder /app/signoz-mcp-server .
RUN chown -R appuser:appgroup /app

USER appuser
EXPOSE 8000
CMD ["./signoz-mcp-server"]
