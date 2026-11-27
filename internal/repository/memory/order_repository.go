package memory

import (
	"context"
	"slices"
	"sync"

	"example.com/order-service/internal/order"
)

type OrderRepository struct {
	mu     sync.RWMutex
	items  []order.Order
	nextID int64
}

func NewOrderRepository() *OrderRepository {
	return &OrderRepository{
		items:  make([]order.Order, 0),
		nextID: 1,
	}
}

func (r *OrderRepository) Create(_ context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	value.ID = r.nextID
	r.nextID++
	r.items = append(r.items, cloneOrder(value))
	return value, nil
}

func (r *OrderRepository) GetByID(_ context.Context, id int64) (order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	index := r.indexByID(id)
	if index < 0 {
		return order.Order{}, order.ErrOrderNotFound
	}
	return cloneOrder(r.items[index]), nil
}

func (r *OrderRepository) List(_ context.Context) ([]order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	items := make([]order.Order, len(r.items))
	for i, value := range r.items {
		items[i] = cloneOrder(value)
	}
	return items, nil
}

func (r *OrderRepository) Update(_ context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	index := r.indexByID(value.ID)
	if index < 0 {
		return order.Order{}, order.ErrOrderNotFound
	}
	r.items[index] = cloneOrder(value)
	return value, nil
}

func (r *OrderRepository) indexByID(id int64) int {
	for i, value := range r.items {
		if value.ID == id {
			return i
		}
	}
	return -1
}

func cloneOrder(value order.Order) order.Order {
	value.Items = slices.Clone(value.Items)
	value.History = slices.Clone(value.History)
	return value
}
