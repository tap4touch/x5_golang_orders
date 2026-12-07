//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/repository/postgres"
	"example.com/order-service/internal/service"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

func TestOrderRepository(t *testing.T) {
	db := newDatabase(t)
	ctx := context.Background()
	repository := postgres.NewOrderRepository(db)
	initial := newOrder()

	created, err := repository.Create(ctx, initial)
	require.NoError(t, err)
	require.Positive(t, created.ID)
	require.Equal(t, initial.Items, created.Items)
	require.Equal(t, initial.CreatedAt, created.CreatedAt)

	read, err := repository.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, created, read)

	second, err := repository.Create(ctx, initial)
	require.NoError(t, err)
	list, err := repository.List(ctx)
	require.NoError(t, err)
	require.Equal(t, []order.Order{created, second}, list)

	_, err = repository.GetByID(ctx, -1)
	require.ErrorIs(t, err, order.ErrOrderNotFound)

	updated := read
	updated.Status = order.StatusProcessing
	updated.History = append(updated.History, order.StatusChange{
		Status:    updated.Status,
		ChangedAt: initial.CreatedAt.Add(time.Second),
	})
	_, err = repository.Update(ctx, updated)
	require.NoError(t, err)
	_, err = repository.Update(ctx, updated)
	require.ErrorIs(t, err, order.ErrInvalidStatusTransition)
	stored, err := repository.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, updated, stored)
	updated.ID = -1
	_, err = repository.Update(ctx, updated)
	require.ErrorIs(t, err, order.ErrOrderNotFound)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = repository.GetByID(cancelled, created.ID)
	require.ErrorIs(t, err, context.Canceled)
}

func TestOrderTransactionsRollback(t *testing.T) {
	db := newDatabase(t)
	ctx := context.Background()
	repository := postgres.NewOrderRepository(db)

	invalid := newOrder()
	invalid.Items[1].Price = 0
	_, err := repository.Create(ctx, invalid)
	require.Error(t, err)

	for _, table := range []string{"orders", "order_items", "order_status_history"} {
		var count int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count))
		require.Zero(t, count, table)
	}

	created, err := repository.Create(ctx, newOrder())
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ALTER TABLE order_status_history ADD CHECK (status <> 'processing')`)
	require.NoError(t, err)

	s := service.NewOrderService(repository)
	_, err = s.UpdateStatus(ctx, created.ID, order.StatusProcessing)
	require.Error(t, err)
	stored, err := repository.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, order.StatusNew, stored.Status)
	require.Equal(t, created.History, stored.History)
}

func TestPostgresAPI(t *testing.T) {
	db := newDatabase(t)
	repository := postgres.NewOrderRepository(db)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	api := httptest.NewServer(handler.NewRouter(service.NewOrderService(repository), logger))
	defer api.Close()
	otherAPI := httptest.NewServer(handler.NewRouter(service.NewOrderService(repository), logger))
	defer otherAPI.Close()

	const orders = "/api/v1/orders"
	require.JSONEq(t, `{"status":"ok"}`, apiRequest(t, api, http.MethodGet, "/health", "", 200))
	require.JSONEq(t, `[]`, apiRequest(t, api, http.MethodGet, orders, "", 200))
	body := `{"items":[{"name":"Keyboard","quantity":2,"price":500000},{"name":"Mouse","quantity":1,"price":150000}]}`
	createdJSON := apiRequest(t, api, http.MethodPost, orders, body, 201)
	var created order.Order
	require.NoError(t, json.Unmarshal([]byte(createdJSON), &created))
	require.EqualValues(t, 1150000, created.TotalPrice)
	path := fmt.Sprintf("%s/%d", orders, created.ID)
	require.JSONEq(t, createdJSON, apiRequest(t, otherAPI, http.MethodGet, path, "", 200))
	require.JSONEq(t, "["+createdJSON+"]", apiRequest(t, otherAPI, http.MethodGet, orders, "", 200))

	type result struct {
		status int
		err    error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, server := range []*httptest.Server{api, otherAPI} {
		go func() {
			<-start
			req, err := http.NewRequest(http.MethodPatch, server.URL+path+"/status", strings.NewReader(`{"status":"processing"}`))
			if err != nil {
				results <- result{err: err}
				return
			}
			req.Header.Set("Content-Type", "application/json")
			res, err := server.Client().Do(req)
			if err != nil {
				results <- result{err: err}
				return
			}
			defer res.Body.Close()
			results <- result{status: res.StatusCode}
		}()
	}
	close(start)
	first, second := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.ElementsMatch(t, []int{200, 409}, []int{first.status, second.status})

	apiRequest(t, otherAPI, http.MethodPatch, path+"/status", `{"status":"completed"}`, 200)
	historyJSON := apiRequest(t, api, http.MethodGet, path+"/history", "", 200)
	var history []order.StatusChange
	require.NoError(t, json.Unmarshal([]byte(historyJSON), &history))
	require.Len(t, history, 3)
	require.Equal(t, order.StatusNew, history[0].Status)
	require.Equal(t, created.CreatedAt, history[0].ChangedAt)
	require.Equal(t, order.StatusProcessing, history[1].Status)
	require.Equal(t, order.StatusCompleted, history[2].Status)
	require.False(t, history[1].ChangedAt.Before(history[0].ChangedAt))
	require.False(t, history[2].ChangedAt.Before(history[1].ChangedAt))

	require.NoError(t, db.Close())
	for _, request := range []struct{ method, path, body string }{
		{http.MethodPost, orders, body},
		{http.MethodGet, orders, ""},
		{http.MethodGet, path, ""},
		{http.MethodPatch, path + "/status", `{"status":"cancelled"}`},
		{http.MethodGet, path + "/history", ""},
	} {
		response := apiRequest(t, api, request.method, request.path, request.body, 500)
		require.JSONEq(t, `{"code":"INTERNAL_ERROR","error":"internal server error"}`, response)
	}
	apiRequest(t, api, http.MethodGet, "/health", "", 200)
}

func newDatabase(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "set TEST_DATABASE_URL to run the PostgreSQL tests")
	databaseURL, err := url.Parse(dsn)
	require.NoError(t, err)
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	schema := fmt.Sprintf("orders_test_%d", time.Now().UnixNano())
	_, err = admin.ExecContext(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
	})

	params := databaseURL.Query()
	params.Set("search_path", schema)
	databaseURL.RawQuery = params.Encode()
	db, err := sql.Open("pgx", databaseURL.String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	migration, err := os.ReadFile("../../../db/migrations/001_orders.up.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	return db
}

func newOrder() order.Order {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return order.Order{
		Items: []order.Item{
			{Name: "Keyboard", Quantity: 2, Price: 500000},
			{Name: "Mouse", Quantity: 1, Price: 150000},
		},
		TotalPrice: 1150000,
		Status:     order.StatusNew,
		CreatedAt:  now,
		History:    []order.StatusChange{{Status: order.StatusNew, ChangedAt: now}},
	}
}

func apiRequest(t *testing.T, server *httptest.Server, method, path, body string, status int) string {
	t.Helper()
	req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	res, err := server.Client().Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	response, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Equal(t, status, res.StatusCode, string(response))
	require.Equal(t, "application/json", res.Header.Get("Content-Type"))
	return string(response)
}
