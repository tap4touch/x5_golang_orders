# Swagger

После запуска сервера [Swagger UI](http://localhost:8080/swagger/index.html) показывает спецификацию с адреса `/swagger/doc.json`.

Чтобы обновить `swagger.json` после правок API, выполни из корня проекта

```bash
go run github.com/swaggo/swag/cmd/swag@v1.16.4 init -d cmd/api,internal/handler,internal/order -g main.go -o docs -ot json
```
