# syntax=docker/dockerfile:1.7
# Two images come out of this file:
#   runtime (default) — the API, worker, transfer and CLI binary, distroless;
#   renderer           — the same binary plus Quarto, the pinned vendor assets
#                       and the seccomp wrapper that keeps renders offline.
ARG GO_IMAGE=golang:1.27-bookworm
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot
ARG DEBIAN_IMAGE=debian:bookworm-slim

# The build stage runs on the build machine and cross-compiles, so a
# multi-architecture build never compiles Go under emulation.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/aifolio ./cmd/aifolio \
    && go run ./tools/vendor deploy/renderer/vendor.lock.json /out/vendor

# The seccomp wrapper is small enough to compile inside the target platform,
# which keeps it a native binary of the image it ships in.
FROM ${DEBIAN_IMAGE} AS offline
RUN apt-get update \
    && apt-get install -y --no-install-recommends gcc libc6-dev libseccomp-dev \
    && rm -rf /var/lib/apt/lists/*
COPY deploy/renderer/offline.c /tmp/offline.c
RUN mkdir -p /out && gcc -D_GNU_SOURCE -O2 -Wall -Wextra -Werror /tmp/offline.c -lseccomp -o /out/offline

FROM ${RUNTIME_IMAGE} AS runtime
COPY --from=build /out/aifolio /aifolio
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/aifolio"]

FROM ${DEBIAN_IMAGE} AS renderer
ARG QUARTO_VERSION=1.10.20
# The architecture comes from the image itself. Checksums are those of the
# release's checksums.txt (quarto-1.10.20-checksums.txt), taken from the file
# itself rather than transcribed.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates libseccomp2 curl \
    && rm -rf /var/lib/apt/lists/* \
    && arch="$(dpkg --print-architecture)" \
    && curl -fsSL --retry 3 -o /tmp/quarto.deb \
       "https://github.com/quarto-dev/quarto-cli/releases/download/v${QUARTO_VERSION}/quarto-${QUARTO_VERSION}-linux-${arch}.deb" \
    && case "${arch}" in \
         amd64) checksum=39e4bc16f807ad7154fd5cc1238a077ff6be3f4015bc493693b598314f247adc ;; \
         arm64) checksum=f501fe3c27d89f7651389f695d3326eabd4074e5faea6050176b62a07c16ce91 ;; \
         *) echo "unsupported architecture ${arch}" >&2; exit 1 ;; \
       esac \
    && echo "${checksum}  /tmp/quarto.deb" | sha256sum -c - \
    && dpkg -i /tmp/quarto.deb && rm /tmp/quarto.deb
COPY --from=offline /out/offline /usr/local/bin/offline
COPY --from=build /out/aifolio /usr/local/bin/aifolio
# The runtime image keeps the binary at /aifolio; answer on both paths.
RUN ln -s /usr/local/bin/aifolio /aifolio
COPY --from=build /out/vendor /opt/vendor
# A named volume mounted at /data inherits this directory's owner (Docker copies
# the mountpoint's ownership into a new volume), so `docker run -v name:/data`
# is writable for the unprivileged process; a fresh volume on a missing path is
# root-owned and the database cannot be opened.
RUN mkdir -p /data && chown 65532:65532 /data
USER 65532:65532
ENTRYPOINT ["offline", "aifolio"]
CMD ["render"]
