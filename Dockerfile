# PrintBox — 多阶段构建，交叉编译 arm64，运行镜像约 12MB
# 运行阶段用 scratch（纯静态二进制 + CA 证书），无需 qemu，任何平台可构建
FROM --platform=$BUILDPLATFORM golang:1.21-alpine AS builder
WORKDIR /src
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0
RUN apk add --no-cache tzdata
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=arm64
ARG VERSION=dev
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X printbox/internal/config.Version=$VERSION" -o /printbox ./cmd/server

FROM scratch
# CA 证书：下载 https 打印文件（/print 的 url 参数）需要
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
# 时区
COPY --from=builder /usr/share/zoneinfo/Asia/Shanghai /etc/localtime
COPY --from=builder /printbox /printbox
VOLUME ["/data"]
EXPOSE 10081
ENTRYPOINT ["/printbox"]
