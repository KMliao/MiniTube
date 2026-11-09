# 单一源码构建阶段产出 API、scheduler 和转码 worker 三个独立可执行文件。
# 使用 Go 1.27 构建；运行镜像选用仍在支持期内的 Alpine 3.22。
# BUILDPLATFORM 允许在不同架构的主机上交叉编译。
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
RUN go mod download

COPY . .
# BuildKit 会提供目标平台参数，按请求构建的镜像架构编译，避免产物固定为 amd64。
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/scheduler ./cmd/scheduler \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker

# API 和 scheduler 共用精简运行时；容器内以非 root 用户运行。
FROM alpine:3.22 AS app-runtime
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S minitube \
    && adduser -S -G minitube -h /app minitube
WORKDIR /app
USER minitube

FROM app-runtime AS api
COPY --from=build --chown=minitube:minitube /out/api /usr/local/bin/api
EXPOSE 8081
ENTRYPOINT ["api"]

FROM app-runtime AS scheduler
COPY --from=build --chown=minitube:minitube /out/scheduler /usr/local/bin/scheduler
ENTRYPOINT ["scheduler"]

# FFmpeg 是 worker 的运行时依赖，因此只安装进 worker 镜像。
FROM alpine:3.22 AS worker
RUN apk add --no-cache ca-certificates tzdata ffmpeg \
    && addgroup -S minitube \
    && adduser -S -G minitube -h /app minitube
WORKDIR /app
USER minitube
COPY --from=build --chown=minitube:minitube /out/worker /usr/local/bin/worker
ENTRYPOINT ["worker"]
