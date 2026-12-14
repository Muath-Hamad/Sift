# Sift — multi-stage build to a distroless static image.
# docs/03-system-architecture.md §16. Target ≤ 20 MB for Sift plus the pinned
# mc (about 31 MB, SIF-150); check with `make size`.

# The builder is pinned to go.mod's Go minor so two builds of one commit use
# one toolchain; bump both together. The runtime image is distroless static,
# which has no shell and no package manager: Sift's binary and mc are all
# there is.
FROM golang:1.27-alpine AS build
WORKDIR /src
# mc, the MinIO client, for the admin's Import from MinIO (SIF-150): the
# usual SIFT_MINIO_COMMAND runs it. MinIO archived mc in 2025 and serves no
# binaries or images any more, so its last release is built from source,
# pinned. It gets no security updates. The pin is the Go pseudo-version of
# its last release, RELEASE.2025-08-13T08-35-41Z: the checksum database
# fixes it for good, where the tag needs the proxy to still look it up. This
# layer comes before Sift's source, so a change to Sift does not rebuild it.
# It is built inside its own module, not with `go install mc@version`: there
# its go.sum vouches for its ~150 dependencies, and only mc itself is looked
# up in sum.golang.org. `go install` looks up every one, and a single dropped
# lookup failed an owner's build (stream error, INTERNAL_ERROR).
ARG MC_VERSION=v0.0.0-20250813083541-7394ce0dd2a8
RUN go mod download github.com/minio/mc@${MC_VERSION} \
 && cd "$(go env GOMODCACHE)/github.com/minio/mc@${MC_VERSION}" \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mc .
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
# The commit and its time for Settings › About › Build (`make image` passes
# them). .dockerignore keeps .git out of the context, so Go cannot stamp
# vcs.* here; without these the row shows the Go version alone.
ARG COMMIT=
ARG COMMIT_TIME=
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X github.com/Muath-Hamad/sift/internal/web.buildCommit=${COMMIT} -X github.com/Muath-Hamad/sift/internal/web.buildCommitTime=${COMMIT_TIME}" \
    -o /sift ./cmd/sift
# An empty /data owned by the nonroot uid: a named volume mounted there
# inherits this ownership on first use, so the service can write to it.
RUN mkdir /data && chown 65532:65532 /data

FROM gcr.io/distroless/static:nonroot
COPY --from=build /sift /sift
COPY --from=build /out/mc /usr/bin/mc
COPY --from=build --chown=65532:65532 /data /data
VOLUME ["/data"]
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/sift"]
