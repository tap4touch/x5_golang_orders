package service_test

import (
	"context"
	"math"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
)

type repositoryStub struct {
	value order.Order
	items []order.Order
}

func (r *repositoryStub) Create(_ context.Context, value order.Order) (order.Order, error) {
	value.ID = 1
	r.value = value
	return value, nil
}

func (r *repositoryStub) GetByID(_ context.Context, id int64) (order.Order, error) {
	if r.value.ID != id {
		return order.Order{}, order.ErrOrderNotFound
	}
	return r.value, nil
}

func (r *repositoryStub) List(_ context.Context) ([]order.Order, error) {
	return r.items, nil
}

func (r *repositoryStub) Update(_ context.Context, value order.Order) (order.Order, error) {
	r.value = value
	return value, nil
}

func TestOrderServiceCreate(t *testing.T) {
	keyboard := order.Item{Name: "Keyboard", Quantity: 2, Price: 500000}
	mouse := order.Item{Name: "Mouse", Quantity: 1, Price: 150000}
	tests := []struct {
		name  string
		items []order.Item
		total int64
	}{
		{name: "one item", items: []order.Item{keyboard}, total: 1000000},
		{name: "two items", items: []order.Item{keyboard, mouse}, total: 1150000},
		{name: "no items"},
		{name: "empty name", items: []order.Item{{Quantity: 1, Price: 1}}},
		{name: "blank name", items: []order.Item{{Name: " ", Quantity: 1, Price: 1}}},
		{name: "zero quantity", items: []order.Item{{Name: "Mouse", Price: 1}}},
		{name: "negative quantity", items: []order.Item{{Name: "Mouse", Quantity: -1, Price: 1}}},
		{name: "zero price", items: []order.Item{{Name: "Mouse", Quantity: 1}}},
		{name: "negative price", items: []order.Item{{Name: "Mouse", Quantity: 1, Price: -1}}},
		{name: "item cost overflows", items: []order.Item{{Name: "Mouse", Quantity: 2, Price: math.MaxInt64}}},
		{name: "total overflows", items: []order.Item{keyboard, {Name: "Mouse", Quantity: 1, Price: math.MaxInt64}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := &repositoryStub{}
			s := service.NewOrderService(repository)
			value, err := s.Create(context.Background(), order.CreateOrderInput{Items: tt.items})
			if tt.total == 0 {
				require.ErrorIs(t, err, order.ErrInvalidOrder)
				require.Equal(t, order.Order{}, repository.value)
				return
			}

			require.NoError(t, err)
			require.EqualValues(t, 1, value.ID)
			require.Equal(t, tt.items, value.Items)
			require.Equal(t, tt.total, value.TotalPrice)
			require.Equal(t, order.StatusNew, value.Status)
			require.False(t, value.CreatedAt.IsZero())
			require.Equal(t, []order.StatusChange{{Status: order.StatusNew, ChangedAt: value.CreatedAt}}, value.History)
			require.Equal(t, value, repository.value)
		})
	}
}

func TestOrderServiceRead(t *testing.T) {
	createdAt := time.Now().UTC().Add(-time.Hour)
	history := []order.StatusChange{
		{Status: order.StatusNew, ChangedAt: createdAt},
		{Status: order.StatusProcessing, ChangedAt: createdAt.Add(time.Minute)},
		{Status: order.StatusCompleted, ChangedAt: createdAt.Add(2 * time.Minute)},
	}
	value := order.Order{ID: 1, Status: order.StatusCompleted, CreatedAt: createdAt, History: history}
	items := []order.Order{value}
	s := service.NewOrderService(&repositoryStub{value: value, items: items})
	ctx := context.Background()

	tests := []struct {
		name string
		id   int64
		err  error
	}{
		{name: "existing order", id: 1},
		{name: "missing order", id: 2, err: order.ErrOrderNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			found, getErr := s.GetByID(ctx, tt.id)
			changes, historyErr := s.History(ctx, tt.id)
			require.ErrorIs(t, getErr, tt.err)
			require.ErrorIs(t, historyErr, tt.err)
			if tt.err == nil {
				require.Equal(t, value, found)
				require.Equal(t, history, changes)
			}
		})
	}

	list, err := s.List(ctx)
	require.NoError(t, err)
	require.Equal(t, items, list)
}

func TestOrderServiceUpdateStatus(t *testing.T) {
	tests := []struct {
		name       string
		from       order.Status
		to         order.Status
		timeOffset time.Duration
		err        error
	}{
		{name: "start processing", from: order.StatusNew, to: order.StatusProcessing},
		{name: "cancel new", from: order.StatusNew, to: order.StatusCancelled},
		{name: "complete processing", from: order.StatusProcessing, to: order.StatusCompleted},
		{name: "cancel processing", from: order.StatusProcessing, to: order.StatusCancelled},
		{name: "clock moved back", from: order.StatusNew, to: order.StatusProcessing, timeOffset: time.Hour},
		{name: "skip processing", from: order.StatusNew, to: order.StatusCompleted, err: order.ErrInvalidStatusTransition},
		{name: "repeat status", from: order.StatusProcessing, to: order.StatusProcessing, err: order.ErrInvalidStatusTransition},
		{name: "return to new", from: order.StatusProcessing, to: order.StatusNew, err: order.ErrInvalidStatusTransition},
		{name: "change completed", from: order.StatusCompleted, to: order.StatusCancelled, err: order.ErrInvalidStatusTransition},
		{name: "change cancelled", from: order.StatusCancelled, to: order.StatusProcessing, err: order.ErrInvalidStatusTransition},
		{name: "unknown status", from: order.StatusNew, to: "shipped", err: order.ErrInvalidStatus},
		{name: "empty status", from: order.StatusNew, err: order.ErrInvalidStatus},
		{name: "missing order", to: order.StatusProcessing, err: order.ErrOrderNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := order.Order{}
			if tt.from != "" {
				changedAt := time.Now().UTC().Add(-time.Minute + tt.timeOffset)
				before = order.Order{
					ID:      1,
					Status:  tt.from,
					History: []order.StatusChange{{Status: tt.from, ChangedAt: changedAt}},
				}
			}
			repository := &repositoryStub{value: before}
			s := service.NewOrderService(repository)
			value, err := s.UpdateStatus(context.Background(), 1, tt.to)
			require.ErrorIs(t, err, tt.err)
			if tt.err != nil {
				require.Equal(t, before, repository.value)
				return
			}

			require.Equal(t, tt.to, value.Status)
			require.Len(t, value.History, 2)
			require.Equal(t, before.History[0], value.History[0])
			require.Equal(t, tt.to, value.History[1].Status)
			require.False(t, value.History[1].ChangedAt.Before(value.History[0].ChangedAt))
			require.Equal(t, value, repository.value)
		})
	}
}
