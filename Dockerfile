# Base images are pinned by digest (Dependabot's docker ecosystem proposes
# digest/tag bumps as reviewable PRs). apk packages deliberately use
# compatible-range constraints instead of exact versions: Alpine replaces
# exact builds in a stable branch (security patches, -rN revisions), so an
# exact pin breaks the build through no fault of this code. The "~" prefix
# operator keeps the known-good series while allowing patch, revision and
# security updates inside it; ca-certificates uses a ">~" floor so newer
# root bundles are always accepted. Prefix levels follow each upstream's
# versioning: curl ships security fixes as minor bumps, the JDK as 21.0.x
# updates, git/zip/unzip as patch releases within their series.
FROM golang:1.26.12-alpine3.25@sha256:d34389256c71ba781b9caf896befc399bc5327885fe91de8d3edf449a6c04b2c AS builder

RUN apk add --no-cache git~2.56 'ca-certificates>~20261020'

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /tamk ./cmd/tamk

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

# Android build tools (aapt2, apksigner, zipalign, kotlinc) are not Alpine
# packages; tamk setup downloads and manages them itself. The runtime only
# needs the JDK (keytool/javac) plus the archive tools the build shells out to.
RUN apk add --no-cache 'ca-certificates>~20261020' openjdk21-jdk~21.0 curl~8 zip~3.0 unzip~6.0

# The binary is self-contained (templates and the library catalog are
# embedded), so copying only the executable is a complete install.
# Per-user state defaults to $HOME/.tamk inside the container.
COPY --from=builder /tamk /usr/local/bin/tamk
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

# Run unprivileged: tamk only writes under its state home, so a
# dedicated user with a writable home is all it needs.
RUN addgroup -S tamk && adduser -S -u 10001 -G tamk -h /home/tamk tamk \
    && mkdir -p /home/tamk/.tamk && chown -R tamk:tamk /home/tamk
ENV HOME=/home/tamk
USER 10001
WORKDIR /home/tamk

EXPOSE 9090 8765

ENTRYPOINT ["tamk"]
