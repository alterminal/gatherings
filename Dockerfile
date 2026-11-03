######################## Build stage ########################
FROM golang:1.26-alpine AS build

WORKDIR /src

# Download modules first so source edits don't invalidate the module layer.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .
# Templates are embedded via embed.FS and all dependencies are pure Go,
# so CGO can be disabled to produce a self-contained static binary.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/server ./cmd/server

######################## Runtime stage ########################
FROM alpine:3.22

# ca-certificates: the app makes outbound HTTPS calls to the OIDC provider
# (discovery, token exchange); without them TLS verification fails.
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 10001 app

USER app
COPY --from=build /out/server /usr/local/bin/gatherings-server

# PORT defaults to 3000 in the app; override with the PORT env var.
EXPOSE 3000
ENTRYPOINT ["/usr/local/bin/gatherings-server"]
