# syntax=docker/dockerfile:1

# --- web stage ---------------------------------------------------------------
# The dashboard bundle is a build artifact, not a source file, so it is not in
# the repository — the image builds it. Runs on the native BUILDPLATFORM: the
# output is plain static assets, identical for every target architecture.
#
# package.json and the lockfile are copied first so `npm ci` reuses its layer
# whenever only src/ changed.
FROM --platform=$BUILDPLATFORM node:26-bookworm-slim@sha256:5df79989ed685e09f0a98019db4cebfb22fb9df1a53c0161664a011f7ff6b0f1 AS web
WORKDIR /web
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# --- build stage -------------------------------------------------------------
# Pinned by digest (Dependabot's docker ecosystem keeps tag+digest current).
# Runs on the native BUILDPLATFORM and cross-compiles to TARGET* so multi-arch
# builds need no QEMU emulation (CGO is disabled).
FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src

# go.sum goes in with go.mod so the download is checked against the pinned
# hashes, not only against the checksum database over the network.
COPY go.mod go.sum ./
RUN go mod download

# The bundle comes from the web stage, never from the build context: a stale
# local dist/ must not be able to reach a released image. go:embed then folds it
# into the binary, so the runtime stage stays a single static file.
COPY . .
COPY --from=web /web/dist ./frontend/dist
ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/kbengine ./cmd/kbengine

# --- runtime stage -----------------------------------------------------------
# distroless/static: no shell, no package manager, runs as a non-root user.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/kbengine /kbengine
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/kbengine"]
# The server binds loopback by default, which inside a container means the
# published port reaches nothing. In a container the interface is the container's
# boundary, so pass --addr :8080 explicitly:
#
#   docker run -p 127.0.0.1:8080:8080 -v $PWD/data:/data kbengine \
#     serve --catalog /data/catalog.json --addr :8080 --allow-open
#
# (the catalog is runtime data, not baked into the image).
