# TripGo

Сервис с HTTP и gRPC для управления поездками, координатами и маршрутами.
Данные хранятся в PostgreSQL. HTTP-типы и серверные интерфейсы сгенерированы
из OpenAPI-контракта.

В ЛР2 сервис разделён по слоям, добавлены тесты, линтер, JSON-логи, трейсы и
метрики. ЛР3 добавляет координаты и фоновый опрос активных поездок через
Push Service. ЛР4 добавляет общий gRPC-транспорт, публикацию завершения поездки,
идемпотентное создание по Kafka-команде, DLQ и наблюдаемость брокера.

## Реализовано в ЛР1

- `POST /api/v1/trips` — создание поездки;
- `GET /api/v1/trips/{tripId}` — получение поездки;
- `POST /api/v1/trips/{tripId}/finish` — завершение поездки;
- `GET /health` и `GET /ready`;
- PostgreSQL через `pgxpool`, SQL через `squirrel`;
- миграции `goose` для `trips` и `trip_status_history`;
- контекстный менеджер транзакций;
- ошибки RFC 9457 в `application/problem+json`;
- graceful shutdown по `SIGINT` и `SIGTERM`;
- дополнительное задание: многостадийная Docker-сборка и запуск в Kubernetes
  рядом с PostgreSQL.

## Требования

- Go 1.27.1;
- GNU Make;
- `protoc` 33.0 для генерации protobuf;
- Docker;
- `tripgoctl` и `kubectl`;
- WSL/Linux shell для команд `Makefile`;
- `golangci-lint` с поддержкой конфигурации v2; проверено на версии 2.15.0;
- C-компилятор и включённый CGO для тестов с `-race` (в Ubuntu — GCC).

`oapi-codegen`, `goose`, `mockgen`, `protoc-gen-go` и `protoc-gen-go-grpc`
закреплены в секции `tool` файла `go.mod`
и запускаются через `go tool`; отдельная глобальная установка не нужна.

## Конфигурация

`tripgoctl environment start` создаёт локальный `.env`. Пример конфигурации
лежит в `.env.example`.

| Переменная | Назначение |
|---|---|
| `HTTP_ADDR` | адрес HTTP-сервера |
| `LOG_LEVEL` | уровень логирования |
| `SHUTDOWN_TIMEOUT` | время graceful shutdown |
| `DATABASE_URL` | URL подключения к PostgreSQL |
| `DATABASE_MAX_CONNS` | максимум соединений в пуле |
| `DATABASE_MIN_CONNS` | минимум соединений в пуле |
| `DATABASE_MAX_CONN_LIFETIME` | время жизни соединения |
| `DATABASE_CONNECT_TIMEOUT` | таймаут подключения и стартового `Ping` |
| `DATABASE_QUERY_TIMEOUT` | таймаут SQL и каждой операции BEGIN/COMMIT/ROLLBACK |
| `OTEL_SERVICE_NAME` | имя сервиса в телеметрии |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | базовый HTTP(S)-адрес OTel Collector |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `http/protobuf` |
| `OTEL_RESOURCE_ATTRIBUTES` | атрибуты ресурса, например namespace и окружение |
| `OTEL_TRACES_SAMPLER` | сэмплирование, например `parentbased_always_on` |

Все переменные из этой таблицы обязательны. Настройки опроса приведены в
разделе [«Опрос устаревших поездок»](#опрос-устаревших-поездок).
Приложение проверяет их наличие, адрес и протокол
OTLP, уровень логов, длительности и размеры пула. Ошибка проверки конфигурации
завершает запуск с ошибкой.

Стандартные настройки экспортёров и сэмплирования читает также OTel SDK.
Блоки `.env.example` для последующих лабораторных текущий сервис не использует.
`.env` и служебный каталог `.tripgo/` не коммитятся.

## Локальный запуск

Команды выполняются из корня проекта в WSL:

В `environment.toml` выбрана ЛР4 с компонентами `postgres`, `observability`
`push` и `redpanda`. Перед запуском окружения проверьте, что Docker daemon доступен из WSL.

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
make migrate
make run
```

Сервис доступен на `http://localhost:8080`.

Адрес сервиса задаётся `HTTP_ADDR`. Адреса PostgreSQL, Grafana, Jaeger,
коллектора и Push Service показывает `tripgoctl connect`. Они могут отличаться между
окружениями. Не нужно перезаписывать сгенерированный `.env` значениями из
`.env.example`.

Во втором терминале:

```bash
curl -i http://localhost:8080/health
curl -i http://localhost:8080/ready
```

`/health` показывает, что процесс запущен. `/ready` выполняет `Ping`
PostgreSQL и при недоступной базе возвращает `503`.

Для машины с небольшим объёмом памяти Go-команды можно запускать так:

```bash
GOMAXPROCS=2 GOFLAGS=-p=1 make migrate
GOMAXPROCS=2 GOFLAGS=-p=1 make run
```

Это ограничения параллельности конкретной команды. Конфигурация линтера из
курса, включая `run.concurrency: 8`, сохранена без изменений.

Если порт 8080 уже занят, сначала проверьте работающий процесс и `/ready`;
не запускайте второй экземпляр на том же порту. Остановка сервиса — `Ctrl+C`
в его терминале. Окружение останавливается отдельно:

```bash
tripgoctl environment stop
```

## Архитектура

```text
cmd/trip-service/main.go       конфигурация, запуск, сигналы и завершение
internal/
  config/                     чтение и валидация env
  container/                  создание и связывание конкретных зависимостей
  domain/trip/                сущность, валидация, переходы статусов, ошибки
  model/                      структуры для передачи данных между слоями
  usecase/trip/{create,get,finish,createposition,listpositions}/
                              бизнес-сценарии, интерфейсы зависимостей
  http/trip/{create,get,finish,createposition,listpositions}/
                              HTTP-разбор, вызов usecase, сборка ответа
  http/domainerror/           единый перевод доменных ошибок в Problem
  http/middleware/            Recover, Tracing, Logging, Metrics
  repository/trip/            SQL и преобразование ошибок PostgreSQL
  worker/positions/           сканер, очередь и пул воркеров
  gateway/push/               HTTP-клиент Push Service
  infra/postgres/             pgxpool и инструментирование запросов
  infra/postgres/transaction/ контекстный менеджер транзакций
  infra/telemetry/            slog, OTel SDK и метрика активных поездок
  generated/                  код, сгенерированный из OpenAPI
migrations/                   схема PostgreSQL, маршрут и индекс опроса
```

Путь обработки запроса:

```text
HTTP handler → usecase → доменная модель
                  ↓
         интерфейс репозитория → SQL-репозиторий → PostgreSQL
         интерфейс TxManager  → менеджер транзакций
```

Стрелки к реализациям показывают вызовы во время работы. В исходном коде
usecase зависит от узких интерфейсов, а не от конкретного SQL-репозитория или
`pgx`. Домен не импортирует HTTP, `chi`, PostgreSQL и OpenTelemetry.
Хендлеры не выполняют SQL; репозиторий не формирует HTTP-ответы.

Интерфейсы объявлены неэкспортируемыми в `contract.go` пакета-потребителя:
хендлер задаёт нужный ему usecase, usecase — методы репозитория, менеджера
транзакций и счётчика. Потребитель не зависит от лишних методов реализации.
Моки генерируются рядом в `mocks_test.go`, без отдельного пакета `mocks`.

`internal/container` вручную создаёт SDK, пул БД, репозиторий, менеджер
транзакций, usecase, хендлеры, HTTP-сервер, Push-гейтвей и пул воркеров.
`main` читает конфигурацию, вызывает контейнер
и управляет жизненным циклом; DI-фреймворк не используется. Глобальные
OTel-провайдеры настраиваются при инициализации инфраструктуры; бизнес-код
получает зависимости через конструкторы.

Доменные ошибки переводятся в HTTP только в `internal/http/domainerror`
через `errors.Is` и `errors.As`. Ответ `500` не содержит текста внутренней
ошибки; подробности остаются в логах.

## HTTP API

| Метод | Путь | Успешный ответ |
|---|---|---|
| `POST` | `/api/v1/trips` | `201 Created` и `Location` |
| `GET` | `/api/v1/trips/{tripId}` | `200 OK` |
| `POST` | `/api/v1/trips/{tripId}/finish` | `200 OK` |
| `POST` | `/api/v1/trips/{tripId}/positions` | `201 Created` и сохранённая точка |
| `GET` | `/api/v1/trips/{tripId}/positions` | `200 OK` и массив `positions` |
| `GET` | `/health` | `200 OK` |
| `GET` | `/ready` | `200 OK` или `503 Service Unavailable` |

Пример создания поездки:

```bash
curl -i -X POST http://localhost:8080/api/v1/trips \
  -H 'Content-Type: application/json' \
  -d '{
    "user_id": "5cb72c04-7650-45c9-a79b-bcdba0631e0c",
    "driver_id": "8860b315-ec86-42eb-a17c-7c163d721ff5",
    "start_point": {"latitude": 59.9398, "longitude": 30.3146},
    "end_point": {"latitude": 59.9290, "longitude": 30.3626},
    "price": 1450
  }'
```

Скопируйте `id` из ответа и выполните в том же терминале:

```bash
TRIP_ID='<id из ответа создания>'
curl -i "http://localhost:8080/api/v1/trips/$TRIP_ID"
curl -i -X POST "http://localhost:8080/api/v1/trips/$TRIP_ID/positions" \
  -H 'Content-Type: application/json' \
  -d "{\"coordinates\":{\"latitude\":59.93,\"longitude\":30.33},\"recorded_at\":\"$(date -u +%FT%TZ)\"}"
curl -i "http://localhost:8080/api/v1/trips/$TRIP_ID/positions"
curl -i -X POST "http://localhost:8080/api/v1/trips/$TRIP_ID/finish"
curl -i -X POST "http://localhost:8080/api/v1/trips/$TRIP_ID/finish"
```

Ожидаются `200`, `201`, `200`, `200`, затем `409 trip_completed`. Маршрут
сортируется по `recorded_at`, затем по `id`. Для поездки без точек возвращается
`{"positions":[]}`. Маршрут доступен и после завершения поездки. Повторное
создание с тем же водителем до завершения его поездки возвращает `409 driver_busy`.

Ошибки возвращаются в `application/problem+json`:

| HTTP | `code` | Условие |
|---|---|---|
| `400` | `invalid_request` | неверный UUID, тело запроса, координаты вне диапазона или `recorded_at` более чем на минуту в будущем |
| `404` | `trip_not_found` | поездка не найдена |
| `409` | `driver_busy` | у водителя есть активная поездка |
| `409` | `trip_completed` | повторное завершение или добавление координаты завершённой поездки |
| `500` | `internal_error` | внутренняя ошибка |

## Команды проекта

```bash
make generate        # OpenAPI и моки через go:generate
make lint            # golangci-lint run ./...
make test            # go test -race -count=2 -cover ./...
make test-integration # PostgreSQL, тег integration, -race -count=2
make migrate         # применить все миграции
make migrate-down    # откатить одну миграцию
make migrate-status  # показать статус миграций
make build           # собрать bin/trip-service
```

Для форматирования: `golangci-lint fmt ./...` (`gofumpt` и `gci`).
Сгенерированные файлы коммитятся; вручную они не редактируются.

`make generate` также генерирует protobuf-сообщения и gRPC-интерфейсы поездок
и Push Service в `internal/generated/trip/v1` и `internal/generated/push/v1`.
Плагины запускаются из Go-модуля, глобальная установка плагинов не нужна.
Сам `protoc` устанавливается отдельно из
[официального релиза 33.0](https://github.com/protocolbuffers/protobuf/releases/tag/v33.0).
Если он не в PATH, передайте путь: `make generate PROTOC=/путь/к/protoc`.
Контракт Push Service сохранён без изменений; локальный Go-путь задаётся
параметрами `Mpush/v1/push.proto` в Makefile. gRPC-сервер и Push-гейтвей
реализованы; их запуск и поведение описаны в разделе ЛР4 ниже.

Unit-тестам БД не нужна. Домен проверяется table-driven тестами, usecase — с
`gomock` для репозитория и менеджера транзакций, хендлеры — через `httptest` с
моком usecase. Отдельно проверяются маппинг ошибок, конфигурация и телеметрия.

Для интеграционных тестов нужны работающее окружение ЛР4, `.env` и применённые
миграции. `make test-integration` загружает `.env`, передаёт `DATABASE_URL` как
`TEST_DATABASE_URL` и запускает тесты репозитория и producer с тегом `integration`.
Тесты создают и удаляют свои данные; проверяются создание, чтение, завершение,
конфликт водителя, сохранение и порядок координат, выборка устаревших поездок и
атомарный откат при ошибке. У воркеров есть управляемый тикер, тесты под `-race`
и проверка утечек горутин через `goleak`.

Для ограниченной параллельности:

```bash
GOMAXPROCS=2 GOFLAGS=-p=1 make generate
GOMAXPROCS=2 GOFLAGS=-p=1 make test
GOMAXPROCS=2 GOFLAGS=-p=1 make test-integration
GOMAXPROCS=2 go build -p 1 ./...
```

Покрытие каждого пакета домена и usecase должно быть не ниже 50%; `make test`
печатает покрытие. Линтер использует исходный конфиг курса без отключений.

В исходном `depguard` заданы правила для domain/usecase; отдельного правила
для HTTP-слоя и запрета локального `internal/generated` в нём нет. Эти
ограничения из матрицы зависимостей ТЗ дополнительно сверены по импортам.

## Принятые решения

### Транзакции

`TransactionManager.Do` открывает транзакцию и сохраняет `pgx.Tx` в
`context.Context`. Репозиторий через `Executor` берёт транзакцию из контекста,
а вне `Do` использует пул.

- успешная функция внутри `Do` приводит к `COMMIT`;
- ошибка или паника приводит к `ROLLBACK`;
- вложенный `Do` переиспользует открытую транзакцию;
- поездка и начальная запись истории создаются атомарно;
- завершение поездки и новая запись истории также выполняются атомарно.

Используется уровень `Read Committed`. Конкурентное создание дополнительно
защищает уникальный индекс, а завершение — условный `UPDATE`, поэтому более
строгий уровень изоляции для этих операций не требуется.

### Конкурентность

Частичный уникальный индекс `trips_one_active_trip_per_driver_idx` запрещает
две активные поездки одного водителя. SQLSTATE `23505` для этого индекса
преобразуется в `409 driver_busy`.

Завершение обновляет только строку со `status = 'active'`. Из двух
конкурентных запросов один завершает поездку, второй получает
`409 trip_completed`.

Доменный `Trip.Finish` проверяет допустимость перехода статуса. Существующий
метод репозитория `Finish(ctx, id)` сохранён: условный SQL `UPDATE` устанавливает
`finished_at` временем PostgreSQL. Результат берётся из `RETURNING`.

Бизнес-логи и счётчики созданных/завершённых поездок записываются после
успешного завершения `Do`, включая `COMMIT`.

Сохранение координаты сначала обновляет `last_position_at` условным `UPDATE`
активной поездки и затем вставляет точку в той же транзакции. `GREATEST`
сохраняет более свежее время, когда старая точка приходит с опозданием.

## Опрос устаревших поездок

```text
Сканер → ограниченная FIFO-очередь → воркеры → Push Service
```

На каждом тике сканер одним SQL-запросом находит активные поездки без свежих
координат. Если точек ещё нет, возраст считается от `started_at`. Результат
отсортирован от самых давно молчащих поездок. Под запрос есть частичный индекс
`trips_active_position_activity_idx`.

Карта под мьютексом удерживает одну запись на поездку до завершения попытки.
После сохранения координаты ожидающая задача отменяется, а воркер пропускает
её запись в канале. Если очередь заполнена, сканер продолжает обход,
записывает `Warn` и увеличивает `tripgo.stale_checks{result="dropped"}`.
Если поездка всё ещё устарела, она снова попадёт в выборку на следующем тике.
Для каждой взятой задачи воркер делает одну попытку `REQUEST_POSITION` через выбранный транспорт.

| Переменная | Значение по умолчанию | Назначение |
|---|---|---|
| `POSITION_CHECK_INTERVAL` | `30s` | интервал между обходами |
| `POSITION_STALE_AFTER` | `60s` | допустимое время без новой координаты |
| `POSITION_WORKERS` | `4` | число воркеров |
| `POSITION_QUEUE_SIZE` | `100` | ёмкость очереди |
| `PUSH_TRANSPORT` | `grpc` | транспорт Push Service: `grpc` или `http` |
| `PUSH_GRPC_ADDR` | адрес из `.env` | обязателен для gRPC push |
| `PUSH_HTTP_URL` | адрес из `.env` | обязателен только для HTTP push |
| `PUSH_REQUEST_TIMEOUT` | `1s` | предел одной попытки |
| `PUSH_ADMIN_URL` | адрес админки заглушки | ручная проверка задержки, приложение его не читает |

Проверьте отправку для активной поездки без координат командой
`tripgoctl environment logs push-service`. Когда координаты приходят регулярно,
поездка перестаёт попадать в выборку. Для теста переполнения используйте 200
активных поездок и `POSITION_QUEUE_SIZE=10`. Для теста медленного Push задайте
задержку через admin API и после проверки сбросьте её:

```bash
. ./.env
PUSH_ADMIN_URL="${PUSH_ADMIN_URL:-$PUSH_HTTP_URL}"
curl -fsS -X POST "$PUSH_ADMIN_URL/admin/behaviour" \
  -H 'Content-Type: application/json' -d '{"latency_ms":5000}'
```

Убедитесь, что сканер продолжает работать, а `/ready` и ручки поездок отвечают.
Затем верните исходную задержку:

```bash
curl -fsS -X POST "$PUSH_ADMIN_URL/admin/behaviour" \
  -H 'Content-Type: application/json' -d '{"latency_ms":0}'
```

При `SIGINT` или `SIGTERM` сервис завершает текущие HTTP-запросы, останавливает
сканер, даёт воркерам обработать очередь и освобождает Push-клиент и пул БД.
Пул БД остаётся доступным до финального сбора телеметрии. Общий бюджет задаёт
`SHUTDOWN_TIMEOUT`.

## Логи, трейсы и метрики

Порядок middleware:

```text
Recover → Tracing → Logging → Metrics → роутер
```

`Recover` перехватывает панику, пишет ошибку со стеком и формирует безопасный
`500 internal_error`. На запрос пишется один итоговый access-лог: `method`,
шаблон `route`, `status`, `duration_ms`, `trace_id`, `span_id`. Для `2xx` и
`4xx` используется `Info`, для `5xx` — `Error`. Тела запросов и ответов не
логируются. Бизнес-события `trip created` и `trip completed` пишутся отдельно.

`otelhttp` создаёт HTTP-спаны и поддерживает W3C `traceparent`. `otelpgx`
подключён на уровне пула; DB-спаны содержат `db.operation.name` и
`db.collection.name`. Ошибки спанов помечаются `codes.Error` и `error.type`.
В имени HTTP-спана и `http.route` используется шаблон, без UUID поездки.

Трейсы и метрики отправляются через OTLP HTTP/protobuf в OTel Collector.
Jaeger показывает отдельные запросы; Prometheus хранит метрики, Grafana
отображает их. Метрики HTTP/БД записываются адаптерами с лейблами курса;
встроенный сбор метрик библиотек отключён через noop-провайдеры для исключения
двойной записи. Недоступность коллектора не блокирует бизнес-запросы;
ошибки экспорта логируются.

| Имя инструмента OTel | Тип | Имя в Prometheus/Grafana |
|---|---|---|
| `http.server.request.duration` | histogram, секунды | `http_server_request_duration_seconds_{bucket,sum,count}` |
| `http.server.active_requests` | up-down counter | `http_server_active_requests` |
| `db.client.operation.duration` | histogram, секунды | `db_client_operation_duration_seconds_{bucket,sum,count}` |
| `tripgo.trips.created` | counter | `tripgo_trips_created_total` |
| `tripgo.trips.completed` | counter | `tripgo_trips_completed_total` |
| `tripgo.trips.active` | observable gauge | `tripgo_trips_active` |

Активные поездки читаются из БД при сборе gauge. Счётчики created/completed
относятся к текущему процессу и сбрасываются при его перезапуске.

Метрики опроса в OpenTelemetry:

| Метрика | Что показывает |
|---|---|
| `tripgo.positions.saved` | число сохранённых координат |
| `tripgo.stale_checks` | постановка в очередь по `result=queued`, `duplicate`, `dropped` |
| `tripgo.position_requests.queue.size` | занятые места в канале |
| `tripgo.position_requests.workers.active` | занятые воркеры |
| `tripgo.position_requests` | исход задачи по `result=success`, `error`, `cancelled` |
| `tripgo.position_requests.duration` | гистограмма фактических HTTP-попыток в секундах по `result` |

В Grafana → Explore → Prometheus для снимка под нагрузкой выберите Time series
и выполните запрос:

```promql
tripgo_position_requests_queue_size or tripgo_position_requests_workers_active
```

В Jaeger найдите `positions.process`. У него есть ссылка на `positions.scan`
и дочерний HTTP-спан Push Service. В запрос к Push передаётся `traceparent`.

### Как посмотреть результат

1. Выполнить запросы создания, чтения и завершения поездки из раздела API.
2. В терминале сервиса найти `trip created` или `trip completed`, скопировать
   `trace_id` и открыть его в Jaeger через Lookup by Trace ID.
3. Раскрыть HTTP-спан и вложенные операции БД. При подготовке снимков получены
   trace ID `ec61c98d657ef4905484ef713698c85d` (создание) и
   `4287c77c3db671bcd62b1dc9c09d9512` (завершение).
4. В Grafana открыть Explore, выбрать Prometheus, режим Code и период,
   включающий время выполнения запросов. Адреса UI — из `tripgoctl connect`.
5. Выполнить запросы ниже. Метрики отправляются периодически; после первых
   HTTP-запросов следует подождать около минуты.

Текущие бизнес-метрики (`Type: Instant`, `Format: Table`):

```promql
{__name__=~"tripgo_trips_(created_total|completed_total|active)"}
```

Средняя длительность HTTP-запросов в секундах (`Type: Range`, `Format: Time series`):

```promql
sum by (http_request_method, http_route, http_response_status_code) (
  http_server_request_duration_seconds_sum
)
/
sum by (http_request_method, http_route, http_response_status_code) (
  http_server_request_duration_seconds_count
)
```

Средняя длительность DB-операций в секундах с теми же настройками:

```promql
sum by (db_operation_name, db_collection_name) (
  db_client_operation_duration_seconds_sum
)
/
sum by (db_operation_name, db_collection_name) (
  db_client_operation_duration_seconds_count
)
```

Оба выражения показывают накопленное среднее с начала работы процесса на
каждый момент графика. Это не перцентили и не среднее только за выбранное окно.
Grafana может предложить `rate()` для счётчиков; для показанного накопленного
среднего деление `sum / count` корректно.

В описание PR ЛР3 приложите снимок метрик пула под нагрузкой и вывод
`EXPLAIN (ANALYZE)` для запроса по нескольким тысячам поездок.

## Docker: дополнительное задание ЛР1

Этот раздел фиксирует дополнительное задание и измерения версии ЛР1.
`deploy/trip-service.yaml` относится к `tripgo-lab-01` и не содержит обязательных
OTel-переменных текущего кода. Приведённые ниже команды Kubernetes относятся к
версии ЛР1; для текущей ЛР2 используйте локальный запуск выше. Размер образа
после добавления OTel заново не измерялся. Адаптация старого манифеста не входит
в обязательную часть ЛР2.

`deploy/Dockerfile` собирает статический бинарник на первой стадии. Итоговый
образ основан на `scratch`, содержит только `/trip-service` и запускает его с
UID/GID `65532:65532`. Исходники, Go toolchain, кеш сборки и локальные конфиги
в итоговый образ не попадают.

Размер собранного образа:

- `4.18 MB` — `CONTENT SIZE`;
- `15.5 MB` — `DISK USAGE` в локальном Docker;
- `11.3 MB` — несжатый слой с бинарником.

### Сборка и запуск

```bash
tripgoctl cluster start
tripgoctl environment start
make migrate

docker build \
  -f deploy/Dockerfile \
  -t localhost:5001/trip-service:lab1 \
  .

docker push localhost:5001/trip-service:lab1
```

Создать Secret с адресом PostgreSQL внутри Kubernetes:

```bash
kubectl create secret generic trip-service-config \
  --namespace tripgo-lab-01 \
  --from-literal=DATABASE_URL='postgres://tripgo:tripgo@postgres:5432/tripgo?sslmode=disable'
```

Запустить сервис:

```bash
kubectl apply -f deploy/trip-service.yaml
kubectl rollout status \
  deployment/trip-service \
  --namespace tripgo-lab-01 \
  --timeout=60s
```

Открыть локальный доступ:

```bash
kubectl port-forward \
  service/trip-service \
  18080:8080 \
  --namespace tripgo-lab-01
```

В другом терминале:

```bash
curl -i http://localhost:18080/ready
```

Ожидаемый ответ: `200 OK` и `{"status":"ok"}`.

### Остановка

```bash
kubectl delete -f deploy/trip-service.yaml
kubectl delete secret trip-service-config --namespace tripgo-lab-01
tripgoctl environment stop
```

## gRPC — ЛР4

HTTP и gRPC вызывают одни и те же экземпляры usecase. gRPC слушает обязательный
`GRPC_ADDR` из env, например `:9091`. Доступны CreateTrip, GetTrip, FinishTrip,
AddPosition, ListPositions и server-streaming WatchTripPositions сервиса
`tripgo.trip.v1.TripService`.
Включены reflection и `grpc.health.v1.Health`.

| Ошибка | gRPC-код |
|---|---|
| Валидация | INVALID_ARGUMENT |
| Поездка не найдена | NOT_FOUND |
| Поездка завершена | FAILED_PRECONDITION |
| Водитель занят | ALREADY_EXISTS |
| Внутренняя ошибка | INTERNAL |

У ListPositions границы from/to включительные, limit=0 означает весь результат.
Фильтр передаётся общему usecase и применяется в PostgreSQL через WHERE/LIMIT,
порядок — recorded_at, id. Диапазон и лимит проверяет домен; HTTP передаёт
пустой фильтр и сохраняет выдачу полного маршрута. Хендлер преобразует результат
через lo.Map.
Сервер проверяет UUID, наличие сообщений и Timestamp; бизнес-правила остаются
в usecase. INTERNAL не раскрывает детали клиенту, исходная ошибка записывается
в лог. Паника перехватывается interceptor’ом, запрос получает INTERNAL.
Для unary и stream порядок — Recover → Tracing → Metrics → Logging.
Recover защищает и хендлер, и остальные interceptor'ы; при панике сохраняются
trace-контекст и статус INTERNAL в наблюдаемости. Server RPC-лог имеет уровень
Info для OK, Warn для ошибок запроса и Error для INTERNAL/UNKNOWN/DATA_LOSS,
UNAVAILABLE/DEADLINE_EXCEEDED/RESOURCE_EXHAUSTED. Исходная причина пишется
один раз в итоговом RPC-логе; клиент получает только безопасный gRPC-статус.

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"service":"tripgo.trip.v1.TripService"}' localhost:9091 grpc.health.v1.Health/Check
grpcurl -plaintext -d '{"trip_id":"<UUID>"}' localhost:9091 tripgo.trip.v1.TripService/GetTrip
```

По умолчанию Push Service использует gRPC (`PUSH_TRANSPORT=grpc`), адрес берётся
из `PUSH_GRPC_ADDR`. HTTP-адаптер сохранён и включается `PUSH_TRANSPORT=http`;
тогда требуется `PUSH_HTTP_URL`. Названия переменных курса сохранены.
ClientConn и stub создаются один раз и переиспользуются; каждый SendPush
ограничен `PUSH_REQUEST_TIMEOUT` через context.WithTimeout. Автоматические
прикладные ретраи не добавлены. UNAVAILABLE, DEADLINE_EXCEEDED и RESOURCE_EXHAUSTED
различаются по коду в логах и метрике `rpc.client.duration`.

Interceptor’ы создают спаны и метрики `rpc.server.duration`/`rpc.client.duration`
в секундах с `rpc.method` и `rpc.grpc.status_code`, переносят W3C TraceContext
через metadata. При SIGINT/SIGTERM HTTP Shutdown и gRPC GracefulStop запускаются
параллельно. После завершения запросов останавливаются сканер и воркеры,
закрываются push-клиент, телеметрия и БД. Общий предел — SHUTDOWN_TIMEOUT;
по его истечении процесс завершается с ошибкой. grpc.Stop не используется.
## События завершения поездки — ЛР4

После успешного commit завершения поездки общий usecase публикует
`TripCompletedEvent` в Kafka. Это одинаково работает для HTTP Finish и gRPC
FinishTrip. Если чтение, обновление, история статуса или commit завершаются
ошибкой, публикация не вызывается.

| Переменная | Значение | Назначение |
|---|---|---|
| `BROKER_BROKERS` | из `.env` | обязательные адреса брокеров host:port через запятую |
| `TRIP_EVENTS_TOPIC` | `trip.events.v1` из `.env` | обязательный топик событий |
| `BROKER_REQUEST_TIMEOUT` | `5s` | предел публикации и сетевых операций writer |

Топик создаёт штатное окружение, приложение его не создаёт. Используется
kafka-go из практики 10: Hash по ключу, RequireAll, синхронное подтверждение.
Writer и transport переиспользуются и закрываются при общем shutdown.
Прикладные повторы и автоматическое создание топиков выключены.

Ключ сообщения — строковый UUID trip_id. JSON содержит event_id, event_type,
trip_id, user_id, driver_id, price, started_at, finished_at, occurred_at.
Деньги — int64 в целых рублях, время — RFC 3339 в UTC. UUID event_id создаётся
один раз при формировании события. Заголовки: event_type=trip.completed,
event_id с тем же UUID, content-type=application/json. W3C TraceContext
передаётся дополнительными Kafka-заголовками, не полем JSON.

Ошибка публикации записывается один раз уровнем Error и увеличивает
tripgo.events.published{event_type="trip.completed",result="error"}.
При подтверждённой отправке result="ok". Длительность в секундах записывается
в messaging.publish.duration с messaging.destination.name. Есть спан publish.

Поездка уже завершена в БД: при отказе брокера HTTP-клиент получает 200,
а gRPC-клиент — успешную completed-поездку. Отката состояния не происходит.
Событие может потеряться, если процесс упал после commit БД до публикации
или отправка не удалась. Таймаут подтверждения также не доказывает, что
брокер не принял сообщение. Атомарности между БД и Kafka здесь нет;
transactional outbox относится к ЛР5 и в этом этапе не добавляется.

`make test-integration` дополнительно проверяет публикацию в реальный топик
штатного окружения. При чтении тест использует собственный случайный trip_id
без consumer-группы. Consumer команд и DLQ описаны ниже.

## Inbox команд создания — ЛР4

Миграция `00005_create_processed_commands.sql` добавляет таблицу по схеме курса:
command_id — первичный ключ, trip_id — внешний ключ на trips с ON DELETE CASCADE,
processed_at — время обработки с DEFAULT now(), отдельный индекс по processed_at.

Сценарий `internal/usecase/trip/createcommand` принимает command_id и параметры
существующего создания поездки. Известная команда возвращает прежний trip_id
и Duplicate=true, включая повтор после завершения поездки. Новый command_id
при занятом водителе возвращает ErrDriverBusy.

Для новой команды общий сценарий создания записывает поездку, начальную
историю статуса и command_id в одной транзакции существующего TxManager.
Запись inbox выполняется после поездки и истории, перед commit: trip_id уже
существует для внешнего ключа. Валидация, создание модели и SQL поездки
переиспользуются. Счётчик и лог создания записываются после успешного commit.

При конкурентной доставке уникальность command_id защищена INSERT ON CONFLICT
DO NOTHING. Проигравшая попытка откатывает свои записи; после отката сценарий
проверяет сохранённую команду и возвращает Duplicate=true с ID победившей поездки.
Такая же проверка после ErrDriverBusy различает конкурентный дубль и новую
команду занятому водителю.

`make test-integration` проверяет на PostgreSQL создание, последовательный
и конкурентный повтор, повтор после завершения, конфликт занятого водителя
и полный откат при ошибке после вставки inbox. Тестовые записи удаляются
по случайным driver_id. Unit-тесты проверяют ошибки чтения, создания,
сохранения, commit и повторной проверки, а также порядок записи метрики.

Сценарий подключён в контейнере как CommandCreator и используется consumer.

## Consumer команд и DLQ — ЛР4

| Переменная | Значение из окружения курса | Назначение |
|---|---|---|
| `TRIP_COMMANDS_TOPIC` | `trip.commands.v1` | обязательный топик команд |
| `TRIP_COMMANDS_DLQ_TOPIC` | `trip.commands.v1.dlq` | обязательный топик DLQ |
| `CONSUMER_GROUP` | `trip-service` | обязательная consumer-группа |
| `CONSUMER_WORKERS` | по умолчанию `3` | положительный предел одновременной обработки |

Адреса берутся из BROKER_BROKERS. Сетевые операции ограничены
BROKER_REQUEST_TIMEOUT. Приложение использует созданные окружением топики.
Команды для ручной проверки публикуются через Redpanda Console по контракту
`contracts/events/README.md`, ключ — driver_id.

Consumer разбирает JSON, UUID, обязательные поля, координаты, целую цену
и issued_at в UTC. Отсутствие координаты отличается от допустимого нуля.
Неизвестные JSON-поля игнорируются. Бизнес-валидация переиспользует
CreateParams.Validate; создание выполняет сценарий inbox из предыдущего этапа.

Для назначенных партиций запускаются отдельные последовательные циклы чтения.
Общий семафор CONSUMER_WORKERS ограничивает число одновременно обрабатываемых
сообщений; очереди reader ограничены. Одна медленная партиция не останавливает
остальные при наличии свободного обработчика. Внутри партиции следующая
команда начинается после обработки и commit предыдущей.

Порядок из лекции 10 сохранён: FetchMessage → обработка → commit, при ошибке
одной попытки — подтверждённая запись в DLQ → commit. Используется
ConsumerGroup.Generation из установленного kafka-go: reader каждой партиции
не имеет собственной группы и ничего автоматически не подтверждает.
Generation.CommitOffsets получает следующую позицию, поэтому здесь передаётся
offset+1. В примере лекции Reader.CommitMessages принимает исходное сообщение
и делает это преобразование самостоятельно.

Duplicate подтверждается без создания поездки. Любая ошибка разбора,
валидации или бизнес-обработки, включая ошибку БД, отправляет исходные
key/value/headers в DLQ. Добавляются dlq.reason, dlq.error, dlq.original_topic,
dlq.original_partition, dlq.original_offset и dlq.occurred_at (RFC 3339 UTC).
Запись в DLQ логируется уровнем Error. DLQ writer синхронный, RequireAll,
MaxAttempts=1. При ошибке DLQ или commit более поздний offset не подтверждается:
текущее назначение прекращается, клиент повторно присоединяется к группе
и начинает с подтверждённых позиций.

Это at-least-once: сбой между commit БД и offset приводит к duplicate через
inbox; сбой между записью DLQ и offset может повторить запись в DLQ.
Цикла повторных вызовов бизнес-обработчика и прикладного backoff нет.
Переподключение к брокеру и повторная доставка неподтверждённых записей
остаются частью восстановления consumer-группы.

При shutdown прекращается чтение и запуск новых команд. Текущие команды
дорабатываются до результата и commit; только затем закрываются readers,
группа и writers. Отмена назначения при ребалансе и принудительная отмена
по общему SHUTDOWN_TIMEOUT не превращаются в ошибку данных для DLQ.
HTTP, gRPC и consumer останавливаются параллельно, до закрытия БД и телеметрии.

Счётчик tripgo.commands.consumed получает result=ok/duplicate/dlq после
успешной обработки либо подтверждённой записи DLQ. Commit offset — отдельная
операция; при повторной доставке счётчик учитывает и повтор. Consumer-спан
`consume` извлекает W3C TraceContext из исходных заголовков и передаёт контекст
сценарию создания и запросам БД.

Unit-тесты проверяют валидацию, результат обработки, сохранность DLQ,
порядок commit, остановку на ошибке DLQ/commit, независимость партиций,
доработку команды и отмену поколения без DLQ. Проверяется отсутствие утечек.
`make test-integration` дополнительно запускает реальный путь
Kafka → consumer → inbox → PostgreSQL, duplicate, DLQ, следующую команду
и ребаланс двух участников. Тест использует случайную группу с offsets
на текущем конце штатного топика, свои UUID и удаляет группу и строки БД.
Произведённые тестовые записи остаются в журнале Kafka до штатного retention.

## Метрики, трейсы и логи — ЛР4

Набор сигналов соответствует `course/homework/docs/observability.md` §4, §6–7.
Гистограммы rpc.server.duration, rpc.client.duration и
messaging.publish.duration записывают секунды. Границы бакетов взяты из
примера лекции 4: 0.05, 0.1, 0.3, 0.8, 1, 2, 5 секунд.
У RPC остаются rpc.method и числовой rpc.grpc.status_code; у публикаций —
messaging.destination.name. Длительность и спан publish есть как у события
завершения, так и у отправки в DLQ.

Серии tripgo.events.published с result=ok/error и event_type=trip.completed,
а также tripgo.commands.consumed с result=ok/duplicate/dlq инициализируются
нулевыми прибавлениями из лекции 4. Это позволяет увидеть ожидаемые результаты
до первой ошибки или команды. Фиктивные наблюдения в гистограммы не добавляются.

tripgo.consumer.lag — ObservableGauge без прикладных лейблов. При сборе метрики
клиент получает начало и конец каждой партиции TRIP_COMMANDS_TOPIC и committed
offsets CONSUMER_GROUP у её координатора. Итог — сумма
`max(0, last_offset - max(committed_offset, first_offset))`.
Без commit отсчёт начинается с первого доступного offset. Так учитываются
retention и все участники группы; длина локальной очереди reader не используется.
Снимки брокера и commit не атомарны, поэтому отрицательная разница ограничена
нулём. Значение описывает отставание в позициях Kafka.

Весь сбор ограничен BROKER_REQUEST_TIMEOUT. При ошибке брокера callback возвращает
ошибку без публикации ложного нуля; следующий сбор снова обращается к брокеру.
Отдельный цикл обработки команд для метрики не создаётся. Клиент lag закрывается
после финального сбора и shutdown OpenTelemetry SDK.

Старт и остановка сервиса, consumer, циклов партиций, сканера и каждого
position worker логируются уровнем Info. Восстанавливаемая ошибка присоединения
к consumer-группе — Warn; отправка в DLQ и невозможность её записи — Error.
Все записи приложения содержат time, level, msg, service, trace_id и span_id.
У событий жизненного цикла вне запроса trace_id/span_id пустые; у обработки
команд, SQL, RPC и публикаций они связываются с текущим спаном.
Тела сообщений и параметры подключения в логи не записываются.

Проверка на стенде:

1. Получить актуальные адреса через `tripgoctl connect`.
2. В Grafana Explore выбрать штатный Prometheus. В экспорте точки и имена
   атрибутов превращаются в подчёркивания, гистограммы имеют суффикс seconds,
   счётчики — total. Например:
   `tripgo_consumer_lag{exported_job="tripgo/trip-service"}`,
   `tripgo_commands_consumed_total{exported_job="tripgo/trip-service"}`,
   `tripgo_events_published_total{exported_job="tripgo/trip-service"}`,
   `rpc_server_duration_seconds_count`, `rpc_client_duration_seconds_count`,
   `messaging_publish_duration_seconds_count`.
   В штатном exporter job/instance приложения доступны как
   exported_job/exported_instance; job/instance самого scrape относятся
   к коллектору. UUID поездок и команд не добавляются в лейблы метрик.
3. В Jaeger открыть trace_id из лога. У Kafka consume родитель — спан
   публикации, чей W3C TraceContext был передан заголовками сообщения.
   У входящего gRPC родитель передаётся metadata, у исходящего push
   создаётся клиентский спан. Worker сохраняет предусмотренный ЛР3 span link
   с породившим его сканированием.

Проверка общего Kafka-трейса публикует CreateTripCommand с producer-спаном
в штатный топик команд из диагностического процесса. В том же трейсе видны
consume и SQL приложения. Сервис публикует TripCompletedEvent в топик событий;
маршрутизация контрактов курса сохраняется. DLQ publish — дочерний спан consume;
исходные key/value/headers, включая первоначальный TraceContext, сохраняются.

Unit-тесты проверяют lag по всем партициям, retention, отсутствие commit,
догнавшую группу, ошибки координатора/брокера и отсутствие ложной точки при
ошибке ObservableGauge. Проверяются счётчики результатов, DLQ publish
(секунды, destination, ошибки спана), RPC и корреляция логов.

## Итоговая проверка ЛР4

```bash
make generate
make lint
make build
make test
tripgoctl environment start
make migrate
make test-integration
make run
```

В WSL при ограниченных ресурсах перед командами можно задать
`GOMAXPROCS=2 GOFLAGS=-p=1`. Если protoc установлен в локальный `bin/`, для
генерации используется `make generate PROTOC=bin/protoc/bin/protoc`.
Unit-тесты и интеграционные тесты запускаются с `-race -count=2`.

Восемь сценариев ТЗ покрыты тестами: пять gRPC-методов и ошибки проверяются
в `internal/grpc/trip/*/handler_test.go`, преобразования — в `convert_test.go`,
Push и прежние сценарии — в `internal/gateway/push` и `internal/usecase/trip`,
контракт публикации — в `internal/producer/tripcompleted`, consumer/DLQ/duplicate —
в `internal/consumer/tripcommands`, атомарность inbox — в
`internal/repository/processedcommands`. Реальный путь команды до PostgreSQL,
ребаланс и lag `0 → 5 → 0` проверяет `make test-integration`.
В `internal/infra/postgres/transaction` проверяются таймаут BEGIN при занятом
пуле, общий контекст вложенной транзакции и rollback после отмены запроса
с сохранением пригодности соединения. BEGIN, COMMIT и ROLLBACK имеют отдельный
лимит `DATABASE_QUERY_TIMEOUT`.

Схема обработки одной партиции:

```mermaid
flowchart TD
  Fetch["FetchMessage"] --> Validate{"Валидная команда?"}
  Validate -->|Да| Create["Общий сценарий: поездка + история + inbox в транзакции"]
  Create -->|ok или duplicate| Commit["Commit исходного offset"]
  Validate -->|Нет| DLQ["Исходное сообщение и dlq.* в DLQ"]
  Create -->|Ошибка одной попытки| DLQ
  DLQ -->|Запись подтверждена| Commit
  DLQ -->|Нет подтверждения| Stop["Остановить назначение без commit"]
  Commit -->|Успех| Fetch
  Commit -->|Ошибка| Stop
```

Сценарии на стенде выполняются с новым command_id и собственными UUID.
Через Redpanda Console публикуются валидная команда, её повтор и битое сообщение;
в DLQ проверяются исходные key/value/headers и все шесть dlq.* заголовков.
После битого сообщения следующая команда должна обрабатываться, lag — уходить
в ноль. HTTP и gRPC сравниваются на одной поездке и её координатах.
При недоступности брокера HTTP продолжает работать; завершённая поездка
сохраняет успешный ответ при ошибке публикации. После возврата брокера consumer
продолжает чтение с подтверждённых offsets. SIGTERM проверяется при текущих
RPC и команде: они дорабатываются в пределах SHUTDOWN_TIMEOUT.

### Решения для защиты

- At-least-once допускает повтор после commit БД до commit Kafka. Inbox по
  command_id в той же транзакции с поездкой и историей возвращает прежний trip_id.
  Новый command_id занятому водителю остаётся конфликтом.
- Ключ driver_id сохраняет порядок команд водителя в партиции. Ключ trip_id
  группирует события поездки. Случайные ключи нарушают такой порядок; общий
  ключ сводит обработку к одной партиции.
- Offset подтверждается после результата сценария или подтверждённой DLQ.
  Commit заранее может потерять команду; падение до commit допускает повтор.
  Публикация DLQ и commit Kafka не атомарны, поэтому DLQ тоже допускает дубли.
- DLQ позволяет разбирать ошибку без бесконечной блокировки партиции. Запись
  сохраняет исходные данные и координаты. Решение о повторной отправке после
  исправления принимает человек; автоматический retry/backoff относится к ЛР5.

Перевод Push на gRPC сохранил прежний интерфейс и бизнес-сценарии.
Изменения `create` связаны с атомарным inbox (`CreateWithRecord`), а `finish` —
с публикацией события после commit. Они добавлены для Kafka, отдельно от замены
Push-гейтвея. В пуле воркеров дополнены только события жизненного цикла по
каталогу наблюдаемости; алгоритм обработки и запросов координат сохранён.
Механизмы ЛР5 в объём ЛР4 не добавлялись.

## Дополнительные задания ЛР4

### Сквозная трассировка gRPC и Kafka

W3C TraceContext передаётся в gRPC metadata и Kafka headers. Исходящий
gRPC-вызов создаёт client span, сервер продолжает его server span.
Producer создаёт `publish` с `messaging.destination.name` и записывает текущий
контекст в заголовки; consumer извлекает его перед созданием `consume`.
SQL-спаны `otelpgx` продолжают контекст consumer. Поля `trace_id` в JSON нет.

Для проверки опубликуйте команду с producer span и W3C-заголовками, затем
найдите его trace_id в Jaeger: в одном трейсе должны быть `publish → consume →
INSERT trips`, запросы истории и inbox. Сервис потребляет только команды;
события завершения предназначены внешним потребителям. Проверки переноса
контекста есть в тестах middleware, producer и processor; stream RPC также
проверяется на сохранение родительского trace_id/span_id.

### WatchTripPositions

`WatchTripPositions(WatchTripPositionsRequest) returns (stream Position)`
принимает `trip_id` и отправляет новые сохранённые координаты без polling.

```bash
grpcurl -plaintext -d '{"trip_id":"<trip_id>"}' \
  localhost:9091 tripgo.trip.v1.TripService/WatchTripPositions
```

Подключите два клиента и сохраните координату через HTTP или gRPC: оба
получат одну и ту же точку после успешного общего сценария и commit БД.
Обёртка `internal/usecase/trip/watchpositions` вызывает существующие Create
и Finish, не дублируя их бизнес-правила. Подписка, сохранение и завершение
одной поездки упорядочены; операции разных поездок не ждут общий I/O-lock.

У каждого подписчика отдельная очередь. `WATCH_POSITIONS_BUFFER_SIZE`
задаёт её размер в точках, значение по умолчанию — 16, допустимы только
положительные числа. Переполнение закрывает соответствующий RPC с
`RESOURCE_EXHAUSTED`; сохранение и остальные клиенты продолжают работать.

Успешный Finish через любой транспорт закрывает подписки с EOF после
отправки накопленного буфера. Ожидание ограничено `SHUTDOWN_TIMEOUT`;
не успевший прочитать клиент получает `RESOURCE_EXHAUSTED`. Подписка на уже
завершённую поездку сразу заканчивается с EOF. Неизвестная поездка даёт
`NOT_FOUND`, неверный UUID — `INVALID_ARGUMENT`. При отмене клиента подписка
удаляется; при остановке сервиса потоки закрываются с `UNAVAILABLE` перед
`GracefulStop`, включая поток с заблокированной отправкой.

Состояние подписок хранится в памяти текущего процесса и удаляется после
отключения клиентов и завершения текущих операций. История не переигрывается:
для неё остаётся ListPositions. Подписка не является долговременной очередью.
Для stream RPC включены tracing, logging, metrics и recover; длительность
в `rpc.server.duration` измеряет время всего RPC в секундах.

Тесты в `internal/usecase/trip/watchpositions`, `internal/grpc/watch_test.go`
и `internal/grpc/trip/watchpositions` проверяют рассылку нескольким клиентам,
изоляцию поездок, порядок, ошибки сохранения и завершения, переполнение,
заблокированный Send, cancel, EOF, shutdown, TraceContext, метрики и goleak.
