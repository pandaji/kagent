FROM --platform=$BUILDPLATFORM golang:1.26 AS builder
ARG TARGETARCH
WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} \
    go build -ldflags="-s -w" -o /sandbox-mcp-server .

FROM gcr.io/distroless/static:nonroot
COPY --from=builder /sandbox-mcp-server /sandbox-mcp-server
USER 65532:65532
ENTRYPOINT ["/sandbox-mcp-server"]
