# Sift — multi-stage build to a distroless static image.
# docs/03-system-architecture.md §16. Target ≤ 20 MB; check with `make size`.

# The builder is pinned to go.mod's Go minor so two builds of one commit use
# one toolchain; bump both together. The runtime image is distroless static,
# which has no shell and no package manager, so the binary is all there is.
FROM golang:1.27-alpine AS build
WORKDIR /src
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
COPY --from=build --chown=65532:65532 /data /data
VOLUME ["/data"]
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/sift"]
