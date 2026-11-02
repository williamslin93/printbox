BINARY=printbox
VERSION=$(shell cat VERSION)
LDFLAGS=-s -w -X printbox/internal/config.Version=$(VERSION)

.PHONY: build build-arm64 build-amd64 docker docker-full docker-push run clean version bump release

# 本机架构编译
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/$(BINARY) ./cmd/server

# 交叉编译 arm64（ARM 边缘设备目标）
build-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/$(BINARY)-arm64 ./cmd/server

build-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/$(BINARY)-amd64 ./cmd/server

# 本地构建 arm64 镜像（version + latest 双标签，轻量版，仅 PDF/图片）
docker:
	docker buildx build --platform linux/arm64 --build-arg VERSION=$(VERSION) -t $(BINARY):$(VERSION) -t $(BINARY):latest --load .

# 本地构建 arm64 完整镜像（含 LibreOffice，支持 Office 转换，约 400MB）
docker-full:
	docker buildx build --platform linux/arm64 -f Dockerfile.full --build-arg VERSION=$(VERSION) -t $(BINARY):full --load .

docker-push:
	docker buildx build --platform linux/arm64 --build-arg VERSION=$(VERSION) -t $(BINARY):$(VERSION) -t $(BINARY):latest --push .

run:
	go run ./cmd/server -config config.yml

clean:
	rm -rf bin

# 查看当前版本
version:
	@echo $(VERSION)

# 版本号 patch +1（写回 VERSION 文件）
bump:
	./scripts/bump-version.sh

# 一键发布：bump 版本 + 构建 + 打包 tar
release:
	./scripts/release.sh
