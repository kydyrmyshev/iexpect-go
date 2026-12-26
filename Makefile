VERSION ?= dev
PORT ?= 18080
LDFLAGS := -s -w -X github.com/kydyrmyshev/iexpect-go.Version=$(VERSION)

.PHONY: build test vet demo image release clean

build:
	go build -ldflags "$(LDFLAGS)" -o bin/iexpect ./cmd/iexpect
	go build -o bin/demoapi ./cmd/demoapi

test:
	go test ./...

vet:
	go vet ./...

# Поднимает demoapi, прогоняет примеры и гасит сервер.
# Порт можно сменить: make demo PORT=8081
demo: build
	@bin/demoapi -addr :$(PORT) & PID=$$!; sleep 1; \
	if ! kill -0 $$PID 2>/dev/null; then \
		echo "demoapi не запустился (порт $(PORT) занят?). Попробуйте: make demo PORT=8081" >&2; \
		exit 1; \
	fi; \
	cd examples && ../bin/iexpect run tests/ -v -base-url http://localhost:$(PORT); CODE=$$?; \
	kill $$PID; exit $$CODE

# Docker-образ (бинарник + Python). Имя образа можно переопределить: make image IMAGE=me/iexpect
IMAGE ?= xpat23/iexpect

# Локальная сборка под текущую платформу — проверить перед публикацией.
image:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) .

# Публикация в Docker Hub: linux/amd64 + linux/arm64, теги VERSION и latest.
# Нужен docker login. Пример: make release VERSION=v0.3.0
release:
	@case "$(VERSION)" in v[0-9]*) ;; *) echo "укажите версию: make release VERSION=v0.3.0" >&2; exit 2;; esac
	go test ./...
	docker buildx build --platform linux/amd64,linux/arm64 \
		--build-arg VERSION=$(VERSION) \
		-t $(IMAGE):$(VERSION) -t $(IMAGE):latest --push .

clean:
	rm -rf bin examples/out
