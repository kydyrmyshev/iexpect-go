# Образ iexpect: бинарник + Python для exec-шагов (скрипты подготовки данных).
# Публикация: make release VERSION=v0.3.0  (linux/amd64 + linux/arm64)

# --- сборка: всегда на платформе сборщика, Go кросс-компилирует без эмуляции ---
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X github.com/kydyrmyshev/iexpect-go.Version=${VERSION}" \
    -o /out/iexpect ./cmd/iexpect

# --- итоговый образ ---
FROM python:3.13-alpine
COPY --from=build /out/iexpect /usr/local/bin/iexpect

# Контейнер обычно запускается от UID пользователя: свой HOME и без __pycache__ в проекте.
ENV HOME=/tmp \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1

# Сюда монтируется папка с тестами (tests/, scripts/, iexpect.yaml, out/).
WORKDIR /work
ENTRYPOINT ["iexpect"]
CMD ["run", "tests/"]
