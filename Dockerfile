FROM golang:1.26.12-alpine3.25 AS builder

RUN apk add --no-cache git ca-certificates

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /tamk ./cmd/tamk

FROM alpine:3.25

# Android build tools (aapt2, apksigner, zipalign, kotlinc) are not Alpine
# packages; tamk setup downloads and manages them itself. The runtime only
# needs the JDK (keytool/javac) plus the archive tools the build shells out to.
RUN apk add --no-cache ca-certificates openjdk21-jdk curl zip unzip

COPY --from=builder /tamk /usr/local/bin/tamk
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

EXPOSE 8080 8765

ENTRYPOINT ["tamk"]
