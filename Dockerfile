FROM golang:1.26.12-alpine3.25 AS builder

# Versions pinned to what Alpine 3.25 ships; bump together with the base image.
RUN apk add --no-cache git=2.56.1-r0 ca-certificates=20261020-r0

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /tamk ./cmd/tamk

FROM alpine:3.25

# Android build tools (aapt2, apksigner, zipalign, kotlinc) are not Alpine
# packages; tamk setup downloads and manages them itself. The runtime only
# needs the JDK (keytool/javac) plus the archive tools the build shells out to.
RUN apk add --no-cache ca-certificates=20261020-r0 openjdk21-jdk=21.0.13.1_p2-r0 curl=8.24.0-r0 zip=3.0-r13 unzip=6.0-r16

COPY --from=builder /tamk /usr/local/bin/tamk
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

EXPOSE 8080 8765

ENTRYPOINT ["tamk"]
