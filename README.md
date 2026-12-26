# iexpect

Тестирование HTTP API тестами на YAML/JSON. Один бинарник: находит тесты в папке, выполняет запросы, проверяет ответы, печатает отчёт. Шаги могут запускать скрипты (например, на Python) для подготовки данных и проверять записи в PostgreSQL. Работает и в CI.

Go-версия [iexpect для PHP](https://github.com/xpat23/iexpect). Исходники: [kydyrmyshev/iexpect-go](https://github.com/kydyrmyshev/iexpect-go).

## Быстрый старт

Нужен Go 1.25+ (или только Docker — см. ниже).

```bash
go mod tidy                      # скачает зависимости, создаст go.sum
make demo                        # соберёт bin/, поднимет demoapi на :18080 и прогонит examples/tests
```

Вручную:

```bash
make build                       # bin/iexpect и bin/demoapi
bin/demoapi -addr :18080 &       # тестовое API (порт как в examples/iexpect.yaml)
cd examples
../bin/iexpect run tests/ -v     # всё зелёное
../bin/iexpect run failing/      # как выглядит упавший тест
```

Если порт 18080 занят: `make demo PORT=8081`.

## Установка

```bash
go install github.com/kydyrmyshev/iexpect-go/cmd/iexpect@latest    # последняя версия
go install github.com/kydyrmyshev/iexpect-go/cmd/iexpect@v0.6.0    # конкретная версия
iexpect version                                                   # iexpect v0.6.0
```

Бинарник попадёт в `$(go env GOPATH)/bin`. Из клона: `go install ./cmd/iexpect`.
Без Go — через Docker, см. [Docker-образ и шаблон для тестов](#docker-образ-и-шаблон-для-тестов).

`iexpect version` показывает версию, подставленную при сборке (`make build VERSION=…`, Docker-образ),
иначе — версию модуля Go (`go install …@v0.6.0`), а для локальной сборки — версию из git (`v0.0.0-…+dirty`).

## Команды

```
iexpect run [flags] <файлы/папки>...   запустить тесты (слово run можно не писать)
iexpect validate <файлы/папки>...      проверить синтаксис без запросов
iexpect gens                           список генераторов данных
iexpect ops                            список операторов проверки
iexpect version
```

Флаги `run` можно ставить до или после путей:

| флаг | что делает |
|---|---|
| `-env staging` | окружение из конфига |
| `-config path` | путь к конфигу (по умолчанию `iexpect.yaml` в текущей папке) |
| `-base-url URL` | перекрыть baseUrl |
| `-parallel 8` | сколько файлов одновременно (по умолчанию 8) |
| `-seed 42` | seed генераторов: тот же seed — те же данные |
| `-filter client*` | только файлы, имя/путь которых содержит строку или подходит под glob |
| `-junit out/junit.xml` | отчёт для CI |
| `-timeout 5s` | таймаут запроса |
| `-var key=value` | переменная (можно несколько) |
| `-v` | подробно, с шагами прошедших тестов |
| `-no-color` | без цветов (также `NO_COLOR=1`) |

Код выхода: `0` — всё прошло, `1` — есть упавшие тесты, `2` — ошибка конфига/синтаксиса/флагов.

## Тестовый файл

Один файл — один сценарий. Шаги выполняются **по порядку**, разные файлы — **параллельно** (до 8 одновременно, меняется флагом `-parallel`). Результат файла печатается сразу, как только он выполнен, поэтому порядок в выводе — порядок завершения (с `-parallel 1` — порядок файлов). Если шаг упал, остальные шаги файла пропускаются (они обычно зависят от его `capture`).

```yaml
name: Category CRUD

vars:
  name: Food ${fake.string(5)}

steps:
  - name: create
    request:
      method: POST
      path: /categories          # к baseUrl; можно и полный http://...
      headers:
        X-Trace: ${uuid}
      query: { lang: ru }
      body:                      # объект/массив -> JSON; строка -> как есть
        name: ${name}
    expect:
      status: 201
      maxTime: 300ms
      headers:
        Content-Type: { $contains: application/json }
      body:
        data.id: { $type: string }
        data.name: ${name}
    capture:
      id: data.id                # дальше доступно как ${id}

  - name: delete
    request: { method: DELETE, path: "/categories/${id}" }
    expect: { status: 204 }
```

Тот же формат в JSON — файлы `.json` (см. `examples/tests/health.json`).

Имена файлов и папок на `_` при обходе папок пропускаются: это заготовки для [`use`](#переиспользование-тестов-use).

Опечатки в ключах (`stauts`, `expct`) — ошибка загрузки, а не молча пропущенная проверка.

## Переиспользование тестов (`use`)

Любой тестовый файл можно целиком подключить как шаг другого теста. Для поста нужен пользователь, для публикации
нужен пост: каждый файл описывает только своё, а остальное подключает.

```yaml
# tests/users/create.yaml — обычный тест
name: Create user
vars:
  name: ${fake.fio(ru)}
  email: ${fake.email}
steps:
  - name: create
    request: { method: POST, path: /users, body: { name: "${name}", email: "${email}" } }
    expect: { status: 201 }
    capture: { userId: data.id }
  - name: delete
    always: true
    request: { method: DELETE, path: "/users/${userId}" }
```

```yaml
# tests/posts/create.yaml
name: Create post
vars: { title: My first post }
steps:
  - use: ../users/create.yaml          # дальше доступен ${userId}
  - name: create
    request: { method: POST, path: /posts, body: { userId: "${userId}", title: "${title}" } }
    expect: { status: 201 }
    capture: { postId: data.id }
```

```yaml
# tests/posts/publish.yaml
name: Publish post
steps:
  - use: create.yaml                   # создаст пользователя и пост: ${userId}, ${postId}
    with: { title: Breaking news }     # необязательно: перекрывает vars подключённого файла
  - name: publish
    request: { method: POST, path: "/posts/${postId}/publish" }
    expect: { status: 200 }
```

- **Путь** — от папки файла, в котором написан `use`; `${...}` в нём нельзя.
- **Файл выполняется целиком**, с проверками. Если он упал, остальные шаги теста пропускаются. В отчёте его шаги видны как
  `Create post › Create user › create`. Каждое подключение создаёт свои данные, тесты друг от друга не зависят.
- **Что доступно после `use`:** всё, что файл сохранил через `capture` (кроме `always`-шагов), в том числе из его собственных `use`.
  Если указать `capture` в самом `use`-шаге, будет доступно только перечисленное; брать можно любые переменные файла, включая `vars`.
  Так один файл подключают дважды:

  ```yaml
  - use: ../users/create.yaml
  - name: second user
    use: ../users/create.yaml
    capture: { secondUserId: userId, secondUserEmail: email }
  ```
- **Переменные изолированы:** подключённый файл видит конфиг, свои `vars` и `with`, но не переменные теста — их передают через `with`.
  Ключ `with`, которого нет в `vars` или `params` файла, — ошибка загрузки.
- **Уборка:** `always`-шаги подключённого файла выполняются в самом конце теста, даже если он упал;
  последним подключён — первым убран. До этого момента данные можно использовать.
- **Заготовки:** подключаемый файл запускается и как самостоятельный тест. Если это не нужно, назовите файл или папку с `_`
  (`_shared/user.yaml`). Обязательные параметры перечисляются в `params`:

  ```yaml
  # tests/_shared/post.yaml
  params: [userId]                   # use без with.userId — ошибка загрузки
  vars: { title: My first post }
  steps: [...]
  ```
- В `use`-шаге можно писать только `name`, `use`, `with`, `capture`, `always`.

Рабочий пример — `examples/tests/posts/`.

## Скрипты: подготовка данных (`exec`)

Шаг может вместо HTTP-запроса запустить команду, например Python-скрипт, который создаёт тестовые данные,
получает токен или чистит базу. Всё, что скрипт печатает в **stdout как JSON**, проверяется через `expect.body`
и сохраняется через `capture` так же, как тело HTTP-ответа.

```yaml
steps:
  - name: create user in DB
    exec:
      cmd: [python3, scripts/create_user.py, --email, "${email}"]   # список — без shell
      env: { DB_URL: "${env.DB_URL}" }      # доп. переменные окружения
      stdin: { role: admin }                # объект -> JSON в stdin, строка — как есть
      timeout: 30s                          # по умолчанию 60s
      # dir: scripts                        # рабочая папка (по умолчанию — где запущен iexpect)
    expect:
      exitCode: 0                           # по умолчанию 0, можно не писать
      maxTime: 5s
      body:
        id: { $type: integer }
    capture:
      userId: id                            # дальше — ${userId}

  - name: login
    request: { method: POST, path: /login, body: { email: "${email}" } }
    expect: { status: 200 }

  - name: delete user
    always: true                            # выполнится, даже если шаги выше упали
    exec:
      cmd: python3 scripts/delete_user.py ${userId}   # строка — через sh -c
```

- **`cmd` списком** передаёт аргументы как есть, без shell: значения с пробелами, кавычками и `$` безопасны.
  **Строкой** выполняется через `sh -c` (можно `|`, `&&`, `>`), но подставленные `${...}` попадают в shell без экранирования.
- **Код выхода** не 0 (или не равен `expect.exitCode`) — шаг упал. Когда шаг падает, в отчёте видны stdout и stderr скрипта:
  отладочные сообщения пишите в stderr.
- **Окружение скрипта:** переменные процесса (в Docker — из `.env`) плюс `IEXPECT_BASE_URL`, `IEXPECT_RUN_ID`, `IEXPECT_SEED` и `exec.env`.
- **Таймаут** убивает скрипт вместе с его дочерними процессами.
- **`always: true`** работает для любых шагов, в том числе HTTP: удобно для уборки.
- В `expect` exec-шага нет `status` и `headers`, у HTTP-шага нет `exitCode`.

## База данных: проверка записей (`sql`)

После API-вызова можно проверить, что в базе всё записалось как надо. Подключение описывается в `iexpect.yaml`
(поддерживаются PostgreSQL, MySQL/MariaDB и MS SQL Server):

```yaml
databases:
  main:
    driver: postgres
    dsn: postgres://app:${env.DB_PASSWORD}@host.docker.internal:5432/app?sslmode=disable
envs:
  staging:
    databases:
      main: { dsn: "postgres://app:${env.STAGING_DB_PASSWORD}@db.staging:5432/app" }
```

| база | `driver` | `dsn` | параметры в `query` |
|---|---|---|---|
| PostgreSQL | `postgres` (по умолчанию) | `postgres://user:pass@host:5432/app?sslmode=disable` | `$1`, `$2` |
| MySQL, MariaDB | `mysql` | `user:pass@tcp(host:3306)/app` | `?`, `?` |
| MS SQL Server | `mssql` | `sqlserver://user:pass@host:1433?database=app` | `@p1`, `@p2` |

Шаг `sql` вместо `request` выполняет запрос. Результат проверяется через `expect.body` и сохраняется через `capture`
так же, как ответ API. Документ результата: `{ "rows": [...], "count": N, "row": <первая строка или null> }`.

```yaml
steps:
  - name: create user
    request: { method: POST, path: /users, body: { email: "${email}" } }
    expect: { status: 201 }
    capture: { userId: data.id }

  - name: user saved in DB
    sql:
      db: main                    # можно не писать, если база одна
      query: SELECT id, email, status, balance, meta, created_at FROM users WHERE id = $1
      args: ["${userId}"]         # параметры запроса (вид зависит от базы, см. таблицу) — без SQL-инъекций
      # timeout: 5s               # по умолчанию — общий timeout
    retry: { timeout: 10s, interval: 500ms }   # ждём, если запись асинхронная
    expect:
      body:
        count: 1
        row.email: ${email}
        row.status: active
        row.balance: 0            # NUMERIC приходит числом
        row.meta.plan: free       # JSON/JSONB — объектом
        row.created_at: { $regex: "^2\\d{3}-" }   # время — строкой RFC3339
    capture: { createdAt: row.created_at }

  - name: cleanup
    always: true
    sql: { query: "DELETE FROM users WHERE id = $1", args: ["${userId}"] }
```

- Значения из базы приводятся к типам, как в JSON: числа (в том числе NUMERIC) становятся числами, JSON/JSONB — объектами,
  `timestamp` — строкой RFC3339, `date` — `2006-01-02`, NULL — `null`.
- `args` подставляются как параметры запроса. `${...}` прямо в тексте `query` тоже работает, но без экранирования.
- Можно и менять данные (подготовка, уборка): INSERT/UPDATE/DELETE. С `RETURNING` возвращённые строки доступны в `rows`.
- Если в `query` несколько команд через `;`, в `rows` попадает первый результат с колонками, а ошибка любой команды роняет шаг.
- **MySQL:** `BOOLEAN` — это `TINYINT`, поэтому приходит числом `1`/`0`. `RETURNING` нет; чтобы получить id новой строки,
  добавьте в `dsn` `?multiStatements=true&interpolateParams=true` и пишите `INSERT …; SELECT LAST_INSERT_ID() AS id` одним
  запросом (в отдельном шаге нельзя: он может попасть в другое соединение).
- **MariaDB:** драйвер тот же (`mysql`), но `JSON` приходит строкой: в MariaDB это псевдоним `LONGTEXT`.
- **MS SQL:** вместо `RETURNING` — `INSERT … OUTPUT inserted.id VALUES …`. `BIT` приходит как `true`/`false`,
  `UNIQUEIDENTIFIER` — строкой в нижнем регистре, JSON из `NVARCHAR` — строкой. Колонкам-выражениям давайте имя:
  `COUNT(*) AS n`. Если у сервера самоподписанный сертификат, добавьте в `dsn` `&TrustServerCertificate=true`.
- Подключение открывается при первом sql-шаге и общее для всех файлов прогона.
- Когда шаг падает, в отчёте видны `args:` и `result:`: что пришло из базы на самом деле.

## Повтор шага (`retry`)

Если запись или статус появляются не сразу (очереди, воркеры), шаг можно повторять, пока проверки не пройдут:

```yaml
- name: order is paid
  request: { method: GET, path: "/orders/${orderId}" }
  retry: { timeout: 30s, interval: 1s }    # interval по умолчанию 500ms
  expect: { body: { data.status: paid } }
```

- Работает для любых шагов: `request`, `sql`, `exec`. `capture` берётся из успешной попытки.
- Если за `timeout` проверки так и не прошли, в отчёте будет ошибка последней попытки и число попыток.
- Для шагов, которые что-то создают (POST), retry повторит и сам запрос. Используйте его для проверок (GET, SELECT).

## Проверки (`expect.body`)

Ключ — путь в ответе, значение — ожидание.

**Пути:** `data.items.0.name`, `data.items[0].name`, `data.items.-1` (последний), `$` — весь ответ.

**Обычное значение** — сравнение на равенство (объекты и массивы — целиком):

```yaml
data.name: Food
data: { id: "${id}", name: Food }
```

**Операторы** — объект, все ключи которого начинаются с `$`. Можно комбинировать и вкладывать:

| оператор | пример | смысл |
|---|---|---|
| `$eq` / `$ne` | `{ $ne: 0 }` | равно / не равно |
| `$exists` | `{ $exists: false }` | поле есть / нет (`null` считается «есть») |
| `$type` | `{ $type: integer }` | `string number integer boolean object array null` |
| `$count` / `$len` | `{ $count: { $gte: 1 } }` | длина массива/объекта/строки |
| `$gt $gte $lt $lte` | `{ $gt: 0, $lt: 100 }` | сравнение чисел или строк |
| `$contains` | `{ $contains: required }` | подстрока / элемент массива / ключ объекта |
| `$regex` | `{ $regex: "^\\d{6}$" }` | регулярное выражение (Go RE2) |
| `$oneOf` | `{ $oneOf: [new, active] }` | одно из значений |
| `$empty` | `{ $empty: true }` | пусто (`[]`, `{}`, `""`) |
| `$not` | `{ $not: { $regex: "^\\d" } }` | инверсия |
| `$each` | см. ниже | для каждого элемента массива |

```yaml
data:
  $each: { $type: object }            # ожидание к элементу
items:
  $each:                              # пути внутри элемента
    id: { $type: string }
    price: { $gt: 0 }
```

Заголовки (`expect.headers`) проверяются так же; значение заголовка — всегда строка.

## Переменные

```
${id}                  переменная (vars, capture, конфиг, -var)
${p.lastName}          поле переменной-объекта
${env.TOKEN}           переменная окружения ОС
${env.PORT:-8080}      значение по умолчанию
${fake.phone(kg)}      генератор
${run.id}  ${run.seed} id и seed текущего прогона
$${literal}            экранирование -> "${literal}"
```

Если строка целиком — один `${...}`, значение подставляется **со своим типом** (`count: ${n}` останется числом). Внутри текста — превращается в строку.

`vars` могут ссылаться друг на друга в любом порядке. Генератор в `vars` вызывается **один раз** — значение одинаковое во всех шагах, поэтому отправленное можно сверить с ответом. Генератор прямо в `body` даёт новое значение при каждом использовании.

## Генераторы тестовых данных

| генератор | пример результата |
|---|---|
| `uuid` | `3f2c…-4…` (v4) |
| `now`, `now(unix)`, `now(2006-01-02)` | текущее время |
| `fake.int(1,100)` | `42` (число) |
| `fake.digits(6)` | `"004215"` |
| `fake.string(8)` | `"kqzmwpra"` |
| `fake.pick(new,active)` | один из вариантов |
| `fake.bool` | `true` |
| `fake.email`, `fake.email(company.kg)` | `test.abcdefgh@example.com` |
| `fake.phone(kg)` | `+996555123456` |
| `fake.phone(ru)` / `fake.phone(kz)` | `+79161234567` / `+77071234567` |
| `fake.phone(0555 ## ## ##)` | маска, `#` — цифра |
| `fake.card(visa)` | `4111 11…` — 16 цифр, проходит **Луна** |
| `fake.card(mc)`, `fake.card(mir)`, `fake.card(elcard)` | тестовые BIN |
| `fake.card(9417,16)` | свой BIN и длина |
| `fake.cardExpiry`, `fake.cvv` | `07/29`, `123` |
| `fake.fio(ru)`, `fake.fio(kg,f)` | `Иванова Анна Сергеевна` (пол согласован) |
| `fake.firstName(kg,m)`, `fake.lastName(ru)`, `fake.middleName(ru,f)` | части ФИО |
| `fake.person(kg)` | объект `{firstName, lastName, middleName, fullName, gender}` |
| `fake.birthDate(18,60)` | `1990-04-12` (возраст 18–60) |
| `fake.kgInn(m)` | ПИН КР: пол + дата рождения + 5 цифр |

> BIN для `elcard` и формат `kgInn` сверь с требованиями своей системы. Свой BIN передаётся цифрами: `fake.card(941700)`.

**Воспроизводимость.** Все генераторы работают от `-seed`. Seed печатается в конце прогона; запусти с тем же `-seed`, чтобы получить те же данные.

**Уникальность.** Если в базе unique-поля, подмешивай id прогона: `email: test+${run.id}.${fake.string(4)}@example.com`.

## Конфиг `iexpect.yaml`

```yaml
defaultEnv: local
timeout: 10s
headers:                       # во все запросы
  Accept: application/json
vars:                          # во все файлы (файл может переопределить)
  tag: autotest-${run.id}
envs:
  local:
    baseUrl: http://localhost:8080
  staging:
    baseUrl: https://staging.example.kg
    headers:
      Authorization: Bearer ${env.STAGING_TOKEN}
databases:                     # для sql-шагов
  main:
    driver: postgres           # или mysql, mssql
    dsn: postgres://app:${env.DB_PASSWORD}@localhost:5432/app?sslmode=disable
```

```bash
STAGING_TOKEN=... iexpect run tests/ -env staging
```

## Свои генераторы и операторы

Ядро — Go-библиотека, `cmd/iexpect/main.go` — тонкая обёртка. Для своих расширений сделай свой `main` — готовый пример в `examples/custom/main.go`:

```go
app := iexpect.New()

// ${bank.account} в тестах
app.Gens["bank.account"] = func(r *rand.Rand, args []string) (any, error) {
	return fmt.Sprintf("1280%012d", r.Int64N(1_000_000_000_000)), nil
}

// data.card: { $luhn: true }
app.Matchers.Register("$luhn", func(_ *matcher.Engine, actual any, exists bool, arg any) error {
	s, _ := actual.(string)
	if !gen.LuhnValid(s) {
		return errors.New("not a valid card number")
	}
	return nil
})

os.Exit(app.Run(os.Args[1:]))
```

```bash
go build -o bin/myexpect ./examples/custom
```

## Структура

```
cmd/iexpect/        бинарник
cmd/demoapi/        тестовое API для примеров
app.go              CLI: флаги, поиск файлов, запуск, отчёты
spec/               формат файла, загрузка, валидация, нормализация чисел
config/             iexpect.yaml и окружения
vars/               ${...}: переменные, env, генераторы
gen/                генераторы данных (карты, телефоны, ФИО…)
jsonpath/           пути вида data.items.0.name
matcher/            сравнение и операторы $...
runner/             выполнение шагов и файлов (exec.go — запуск команд, sql.go — запросы к базе, use.go — подключение файлов, retry)
report/             консоль и JUnit XML
internal/demoapi/   обработчики тестового API
examples/           конфиг и примеры тестов (tests/ — зелёные, failing/ — как выглядит падение)
Dockerfile          образ xpat23/iexpect: сборка Go + python:3.13-alpine
```

## Docker-образ и шаблон для тестов

Для тех, кто только пишет тесты, iexpect поставляется готовым образом
[`xpat23/iexpect`](https://hub.docker.com/r/xpat23/iexpect/tags) (linux/amd64 + linux/arm64, с Python для exec-шагов)
и шаблоном-каркасом [kydyrmyshev/iexpect](https://github.com/kydyrmyshev/iexpect) (локально — `../iexpect`):
Makefile, compose, тонкий Dockerfile для своих pip-пакетов, примеры тестов. Пользователь копирует шаблон один раз,
а обновляется, меняя `IEXPECT_VERSION` в своём Makefile.

Текущая версия — **v0.6.0**.

Выпуск новой версии:

```bash
make image VERSION=dev           # 1. локальная сборка под текущую платформу — проверить
git commit -am "..." && git push # 2. изменения — в kydyrmyshev/iexpect-go
make release VERSION=v0.6.1      # 3. go test, сборка amd64+arm64, push тегов образа v0.6.1 и latest (нужен docker login)
git tag -a v0.6.1 -m "iexpect v0.6.1" && git push origin v0.6.1   # 4. git-тег = версия образа (для go install)
```

5. В шаблоне `../iexpect`: поменять `IEXPECT_VERSION` в `Makefile` (и в примерах README), проверить `make test`,
   закоммитить и запушить.
6. Добавить строку в таблицу «Версии» ниже.

Другое имя образа: `make release IMAGE=me/iexpect VERSION=...`.

Образ собирается из исходников (многоэтапный `Dockerfile`): Go кросс-компилируется под обе архитектуры без эмуляции,
итоговый образ — `python:3.13-alpine` с бинарником в `/usr/local/bin/iexpect`, `WORKDIR /work`.

### Версии

| версия | что нового |
|---|---|
| v0.6.0 | `use`: любой тестовый файл можно целиком подключить как шаг другого теста (`with`, `params`, уборка в конце); файлы и папки на `_` пропускаются при обходе папок |
| v0.5.0 | драйверы MySQL/MariaDB и MS SQL Server для `sql`-шагов; `real` в PostgreSQL приходит без хвоста (`1.1`, а не `1.100000023841858`) |
| v0.4.1 | исправлен вывод sql-шага без выбранной базы |
| v0.4.0 | `sql`-шаги (PostgreSQL), `databases` в конфиге, `retry` для любых шагов |
| v0.3.0 | первый Docker-образ `xpat23/iexpect` (amd64 + arm64, с Python); шаблон на готовом образе |
| v0.2.0 | `exec`-шаги (скрипты подготовки данных), `always: true` |
| v0.1.1 | вывод результата по мере выполнения файлов, исправлено время файла (было 0ms) |
| v0.1.0 | первая версия (`-parallel` по умолчанию 8) |

## Разработка

```bash
make test                        # go test ./...
make vet                         # go vet ./...
make build                       # bin/iexpect и bin/demoapi под текущую систему
make demo                        # demoapi + examples/tests (PORT=18080 по умолчанию)
make image                       # Docker-образ xpat23/iexpect:dev под текущую платформу
make release VERSION=v0.6.1      # публикация образа в Docker Hub (amd64 + arm64)
make clean
```

Интеграционным тестам sql-шагов нужны настоящие базы; тесты, для которых не задана переменная с DSN, пропускаются:

```bash
docker run -d --rm --name iexpect-test-pg -e POSTGRES_PASSWORD=pw -p 55432:5432 postgres:17-alpine
docker run -d --rm --name iexpect-test-mysql -e MYSQL_ROOT_PASSWORD=pw -e MYSQL_DATABASE=app -p 53306:3306 mysql:8.4
docker run -d --rm --name iexpect-test-mssql -e ACCEPT_EULA=Y -e MSSQL_SA_PASSWORD='Passw0rd!' -p 51433:1433 mcr.microsoft.com/mssql/server:2022-latest

# подождите, пока базы запустятся (MySQL и MS SQL — до минуты)
IEXPECT_TEST_PG_DSN='postgres://postgres:pw@localhost:55432/postgres?sslmode=disable' \
IEXPECT_TEST_MYSQL_DSN='root:pw@tcp(localhost:53306)/app' \
IEXPECT_TEST_MSSQL_DSN='sqlserver://sa:Passw0rd!@localhost:51433?database=master&TrustServerCertificate=true' \
go test -race ./...

docker stop iexpect-test-pg iexpect-test-mysql iexpect-test-mssql
```
