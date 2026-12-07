package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"example.com/order-service/internal/order"
	"github.com/go-chi/chi/v5"
)

// @Summary Create an order
// @Description Calculates the total price and sets the status to new.
// @Tags orders
// @Accept json
// @Produce json
// @Param order body order.CreateOrderInput true "Order items"
// @Success 201 {object} order.Order "Order created"
// @Failure 400 {object} errorResponse "Invalid JSON or order data"
// @Failure 500 {object} errorResponse "Database or internal error"
// @Router /api/v1/orders [post]
func (h *Handler) createOrder(w http.ResponseWriter, r *http.Request) {
	var input order.CreateOrderInput
	if !readJSON(w, r, &input) {
		return
	}
	value, err := h.service.Create(r.Context(), input)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, value)
}

// @Summary List orders
// @Description Returns orders in creation order.
// @Tags orders
// @Produce json
// @Success 200 {array} order.Order "List of orders"
// @Failure 500 {object} errorResponse "Database or internal error"
// @Router /api/v1/orders [get]
func (h *Handler) listOrders(w http.ResponseWriter, r *http.Request) {
	items, err := h.service.List(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// @Summary Get an order by ID
// @Tags orders
// @Produce json
// @Param id path int true "Order ID" minimum(1) Format(int64)
// @Success 200 {object} order.Order "Order details"
// @Failure 400 {object} errorResponse "Invalid order ID"
// @Failure 404 {object} errorResponse "Order not found"
// @Failure 500 {object} errorResponse "Database or internal error"
// @Router /api/v1/orders/{id} [get]
func (h *Handler) getOrder(w http.ResponseWriter, r *http.Request) {
	id, ok := readOrderID(w, r)
	if !ok {
		return
	}
	value, err := h.service.GetByID(r.Context(), id)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

// @Summary Change order status
// @Description Allowed transitions are new to processing or cancelled, and processing to completed or cancelled.
// @Tags orders
// @Accept json
// @Produce json
// @Param id path int true "Order ID" minimum(1) Format(int64)
// @Param status body order.UpdateStatusInput true "Requested status"
// @Success 200 {object} order.Order "Order with updated status"
// @Failure 400 {object} errorResponse "Invalid order ID, JSON or status"
// @Failure 404 {object} errorResponse "Order not found"
// @Failure 409 {object} errorResponse "Status transition is not allowed"
// @Failure 500 {object} errorResponse "Database or internal error"
// @Router /api/v1/orders/{id}/status [patch]
func (h *Handler) updateOrderStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := readOrderID(w, r)
	if !ok {
		return
	}
	var input order.UpdateStatusInput
	if !readJSON(w, r, &input) {
		return
	}
	value, err := h.service.UpdateStatus(r.Context(), id, input.Status)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

// @Summary Get order status history
// @Description Returns statuses in chronological order, starting with new.
// @Tags orders
// @Produce json
// @Param id path int true "Order ID" minimum(1) Format(int64)
// @Success 200 {array} order.StatusChange "Order status history"
// @Failure 400 {object} errorResponse "Invalid order ID"
// @Failure 404 {object} errorResponse "Order not found"
// @Failure 500 {object} errorResponse "Database or internal error"
// @Router /api/v1/orders/{id}/history [get]
func (h *Handler) orderHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := readOrderID(w, r)
	if !ok {
		return
	}
	history, err := h.service.History(r.Context(), id)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func readOrderID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INVALID_ORDER_ID", "invalid order ID")
		return 0, false
	}
	return id, true
}

func readJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(r.Body)
	if decoder.Decode(value) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "invalid JSON body")
		return false
	}
	return true
}
