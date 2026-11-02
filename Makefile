BINARY=printbox
VERSION?=0.1.0

.PHONY: build build-arm64 build-amd64 docker docker-push run clean

# 本机架构编译
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY) ./cmd/server

# 交叉编译 arm64（ARM 边缘设备目标）
build-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY)-arm64 ./cmd/server

build-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY)-amd64 ./cmd/server

# 本地构建 arm64 镜像
docker:
	docker buildx build --platform linux/arm64 -t $(BINARY):$(VERSION) --load .

docker-push:
	docker buildx build --platform linux/arm64 -t $(BINARY):$(VERSION) --push .

run:
	go run ./cmd/server -config config.yml

clean:
	rm -rf bin
