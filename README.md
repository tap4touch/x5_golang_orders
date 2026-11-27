# Сервис заказов

REST API на Go для создания заказов и изменения их статусов.

## Запуск

Нужен Go 1.22 или новее. Из корня проекта 

```bash
go run ./cmd/api
```

По умолчанию сервер слушает порт `8080`. Другой адрес можно указать в переменной окружения `HTTP_ADDR`.

```bash
curl -i http://localhost:8080/health
```

Потестировать можно в [Swagger UI](http://localhost:8080/swagger/index.html).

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

Цена указывается в минимальных денежных единицах, например в копейках. У этого заказа `total_price` будет `1150000`. Новый заказ получает статус `new`. Из него можно перейти в `processing` или `cancelled`, а из `processing` — в `completed` или `cancelled`. 

## Структура

- `cmd/api` запускает сервер.
- `internal/handler` обрабатывает HTTP-запросы.
- `internal/service` проверяет заказы, считает стоимость и меняет статусы.
- `internal/order` содержит модели, ошибки и интерфейс репозитория.
- `internal/repository/memory` хранит заказы.
- `docs` содержит спецификацию Swagger.

## Проверки

```bash
go test ./...
go test ./internal/service -cover
go test -race ./...
go vet ./...
go build ./...
```
