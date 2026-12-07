# Сервис заказов

REST API на Go для создания заказов и изменения их статусов.

## Запуск

```bash
cp .env.example .env
docker compose up -d
```

Compose запустит PostgreSQL, применит миграции через `golang-migrate` и затем запустит API. 

```bash
curl -i http://localhost:8080/health
```

Запросы можно отправлять через [Swagger UI](http://localhost:8080/swagger/index.html). [pgAdmin](http://localhost:5050) использует логин и пароль из `.env`. Нужно добавить сервер с адресом `postgres`, портом `5432` и реквизитами `POSTGRES_DB`, `POSTGRES_USER` и `POSTGRES_PASSWORD`.

Порты и локальные пароли задаются в `.env`.

## Маршруты

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/health` | Проверить, что сервис запущен |
| POST | `/api/v1/orders` | Создать заказ |
| GET | `/api/v1/orders` | Получить список заказов |
| GET | `/api/v1/orders/{id}` | Получить заказ по ID |
| PATCH | `/api/v1/orders/{id}/status` | Изменить статус |
| GET | `/api/v1/orders/{id}/history` | Получить историю статусов |

Пример тела для создания заказа

```json
{
  "items": [
    {"name": "Keyboard", "quantity": 2, "price": 500000},
    {"name": "Mouse", "quantity": 1, "price": 150000}
  ]
}
```

Цена указывается в минимальных денежных единицах, например в копейках. Новый заказ получает статус `new`. Из него можно перейти в `processing` или `cancelled`, а из `processing` — в `completed` или `cancelled`. 

## Структура

- `cmd/api` запускает сервер.
- `internal/handler` обрабатывает HTTP-запросы.
- `internal/service` проверяет заказы, считает стоимость и меняет статусы.
- `internal/order` содержит модели, ошибки и интерфейс репозитория.
- `internal/repository/postgres` сохраняет заказы в PostgreSQL.
- `db/migrations` содержит миграции схемы.
- `docs` содержит спецификацию Swagger.

## Миграции и остановка

`001_orders.up.sql` создаёт таблицы `orders`, `order_items` и `order_status_history`. Парный файл `001_orders.down.sql` удаляет их. `golang-migrate` хранит текущую версию в `schema_migrations`.

Для отката и повторного применения

```bash
docker compose stop api
docker compose run --rm migrate down 1
docker compose run --rm migrate up
docker compose up -d --wait api
```

Откат миграции `001` удаляет заказы вместе с таблицами. Повторный `up` создаёт пустую схему.

## Проверки

```bash
go test ./...
go test ./internal/service -cover
```

Интеграционные тесты запускаются с тегом `integration`. При стандартных значениях `.env.example` и запущенном PostgreSQL

```bash
TEST_DATABASE_URL='postgres://orders@127.0.0.1:5432/orders?sslmode=disable' \
PGPASSWORD=orders_dev go test -race -tags=integration -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
```

Тесты создают и удаляют собственные схемы. Команды выше запускают все группы тестов и выводят общий отчёт по покрытию. Для проверки порога по бизнес-логике используется `go test ./internal/service -cover`.
