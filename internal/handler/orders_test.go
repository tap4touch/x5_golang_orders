package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/repository/memory"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
)

const ordersPath = "/api/v1/orders"
const orderBody = `{"items":[{"name":"Keyboard","quantity":2,"price":500000},{"name":"Mouse","quantity":1,"price":150000}]}`

func TestOrderAPI(t *testing.T) {
	router := newRouter()
	response := request(router, http.MethodGet, "/health", "")
	require.Equal(t, http.StatusOK, response.Code)
	require.JSONEq(t, `{"status":"ok"}`, response.Body.String())

	response = request(router, http.MethodGet, ordersPath, "")
	require.Equal(t, http.StatusOK, response.Code)
	require.JSONEq(t, `[]`, response.Body.String())

	first := createOrder(t, router)
	second := createOrder(t, router)
	require.EqualValues(t, 1, first.ID)
	require.EqualValues(t, 2, second.ID)
	require.EqualValues(t, 1150000, first.TotalPrice)
	require.Equal(t, order.StatusNew, first.Status)
	require.Len(t, first.Items, 2)
	require.False(t, first.CreatedAt.IsZero())

	response = request(router, http.MethodGet, ordersPath+"/1", "")
	require.Equal(t, http.StatusOK, response.Code)
	var found order.Order
	decode(t, response, &found)
	require.Equal(t, first, found)

	response = request(router, http.MethodGet, ordersPath, "")
	require.Equal(t, http.StatusOK, response.Code)
	var items []order.Order
	decode(t, response, &items)
	require.Equal(t, []order.Order{first, second}, items)

	for _, status := range []order.Status{order.StatusProcessing, order.StatusCompleted} {
		response = request(router, http.MethodPatch, ordersPath+"/1/status", `{"status":"`+string(status)+`"}`)
		require.Equal(t, http.StatusOK, response.Code)
		var updated order.Order
		decode(t, response, &updated)
		require.Equal(t, status, updated.Status)
	}

	response = request(router, http.MethodGet, ordersPath+"/1/history", "")
	require.Equal(t, http.StatusOK, response.Code)
	var history []order.StatusChange
	decode(t, response, &history)
	require.Len(t, history, 3)
	require.Equal(t, order.StatusChange{Status: order.StatusNew, ChangedAt: first.CreatedAt}, history[0])
	require.Equal(t, order.StatusProcessing, history[1].Status)
	require.Equal(t, order.StatusCompleted, history[2].Status)
	require.False(t, history[1].ChangedAt.Before(history[0].ChangedAt))
	require.False(t, history[2].ChangedAt.Before(history[1].ChangedAt))
}

func TestOrderAPIErrors(t *testing.T) {
	router := newRouter()
	createOrder(t, router)

	tests := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"broken JSON", http.MethodPost, ordersPath, `{"items":`, 400, "INVALID_JSON"},
		{"extra JSON value", http.MethodPost, ordersPath, orderBody + ` {}`, 400, "INVALID_JSON"},
		{"empty order", http.MethodPost, ordersPath, `{"items":[]}`, 400, "INVALID_ORDER"},
		{"invalid item", http.MethodPost, ordersPath, `{"items":[{"name":"Mouse","quantity":0,"price":1}]}`, 400, "INVALID_ORDER"},
		{"invalid ID", http.MethodGet, ordersPath + "/abc", "", 400, "INVALID_ORDER_ID"},
		{"zero ID", http.MethodPatch, ordersPath + "/0/status", `{"status":"processing"}`, 400, "INVALID_ORDER_ID"},
		{"missing order", http.MethodGet, ordersPath + "/99", "", 404, "ORDER_NOT_FOUND"},
		{"missing history", http.MethodGet, ordersPath + "/99/history", "", 404, "ORDER_NOT_FOUND"},
		{"missing order on update", http.MethodPatch, ordersPath + "/99/status", `{"status":"processing"}`, 404, "ORDER_NOT_FOUND"},
		{"invalid update JSON", http.MethodPatch, ordersPath + "/1/status", `{"status":1}`, 400, "INVALID_JSON"},
		{"unknown status", http.MethodPatch, ordersPath + "/1/status", `{"status":"shipped"}`, 400, "INVALID_STATUS"},
		{"forbidden transition", http.MethodPatch, ordersPath + "/1/status", `{"status":"completed"}`, 409, "INVALID_STATUS_TRANSITION"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := request(router, tt.method, tt.path, tt.body)
			require.Equal(t, tt.status, response.Code)
			var body map[string]string
			decode(t, response, &body)
			require.Len(t, body, 2)
			require.Equal(t, tt.code, body["code"])
			require.NotEmpty(t, body["error"])
		})
	}
}

func TestOrderAPIConcurrentRequests(t *testing.T) {
	router := newRouter()
	ids := make(map[int64]bool)
	for _, response := range concurrentRequests(router, http.MethodPost, ordersPath, orderBody) {
		require.Equal(t, http.StatusCreated, response.Code)
		var value order.Order
		decode(t, response, &value)
		require.False(t, ids[value.ID], "duplicate order ID %d", value.ID)
		ids[value.ID] = true
	}
	response := request(router, http.MethodGet, ordersPath, "")
	require.Equal(t, http.StatusOK, response.Code)
	var items []order.Order
	decode(t, response, &items)
	require.Len(t, items, len(ids))

	successes := 0
	for _, response := range concurrentRequests(router, http.MethodPatch, ordersPath+"/1/status", `{"status":"processing"}`) {
		if response.Code == http.StatusOK {
			successes++
		} else {
			require.Equal(t, http.StatusConflict, response.Code)
		}
	}
	require.Equal(t, 1, successes)

	response = request(router, http.MethodGet, ordersPath+"/1/history", "")
	require.Equal(t, http.StatusOK, response.Code)
	var history []order.StatusChange
	decode(t, response, &history)
	require.Len(t, history, 2)
	require.Equal(t, order.StatusProcessing, history[1].Status)
}

func TestRoutingErrors(t *testing.T) {
	router := newRouter()
	response := request(router, http.MethodGet, "/api/v1/missing", "")
	require.Equal(t, http.StatusNotFound, response.Code)
	require.JSONEq(t, `{"code":"NOT_FOUND","error":"route not found"}`, response.Body.String())

	response = request(router, http.MethodPut, ordersPath, "")
	require.Equal(t, http.StatusMethodNotAllowed, response.Code)
	require.ElementsMatch(t, []string{http.MethodGet, http.MethodPost}, response.Header().Values("Allow"))
	require.JSONEq(t, `{"code":"METHOD_NOT_ALLOWED","error":"method not allowed"}`, response.Body.String())
}

func TestSwaggerConcurrentRequests(t *testing.T) {
	for _, response := range concurrentRequests(newRouter(), http.MethodGet, "/swagger/doc.json", "") {
		require.Equal(t, http.StatusOK, response.Code)
		var document struct {
			Paths map[string]map[string]json.RawMessage
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &document))
		require.Len(t, document.Paths, 5)
		require.Contains(t, document.Paths[ordersPath], "post")
	}
}

type failingService struct {
	handler.OrderService
	get func() (order.Order, error)
}

func (s failingService) GetByID(_ context.Context, _ int64) (order.Order, error) {
	return s.get()
}

func TestOrderAPIInternalErrors(t *testing.T) {
	tests := []struct {
		name string
		get  func() (order.Order, error)
	}{
		{"service error", func() (order.Order, error) { return order.Order{}, errors.New("internal details") }},
		{"panic", func() (order.Order, error) { panic("internal details") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			router := handler.NewRouter(failingService{get: tt.get}, logger)
			response := request(router, http.MethodGet, ordersPath+"/1", "")
			require.Equal(t, http.StatusInternalServerError, response.Code)
			require.Equal(t, "application/json", response.Header().Get("Content-Type"))
			require.JSONEq(t, `{"error":"internal server error","code":"INTERNAL_ERROR"}`, response.Body.String())
			require.Contains(t, logs.String(), "internal details")
			for _, field := range []string{`"method":"GET"`, `"path":"/api/v1/orders/1"`, `"status":500`, `"duration":`, `"request_id":`} {
				require.Contains(t, logs.String(), field)
			}
			require.Equal(t, http.StatusOK, request(router, http.MethodGet, "/health", "").Code)
		})
	}
}

func newRouter() http.Handler {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return handler.NewRouter(service.NewOrderService(memory.NewOrderRepository()), logger)
}

func request(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	return response
}

func createOrder(t *testing.T, router http.Handler) order.Order {
	t.Helper()
	response := request(router, http.MethodPost, ordersPath, orderBody)
	require.Equal(t, http.StatusCreated, response.Code)
	var value order.Order
	decode(t, response, &value)
	return value
}

func concurrentRequests(router http.Handler, method, path, body string) []*httptest.ResponseRecorder {
	responses := make([]*httptest.ResponseRecorder, 16)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range responses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			responses[i] = request(router, method, path, body)
		}()
	}
	close(start)
	wg.Wait()
	return responses
}

func decode(t *testing.T, response *httptest.ResponseRecorder, value any) {
	t.Helper()
	require.Equal(t, "application/json", response.Header().Get("Content-Type"))
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), value))
}
