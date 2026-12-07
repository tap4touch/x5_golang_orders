package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"example.com/order-service/internal/order"
)

type OrderRepository struct {
	db *sql.DB
}

func NewOrderRepository(db *sql.DB) *OrderRepository {
	return &OrderRepository{db: db}
}

func (r *OrderRepository) Create(ctx context.Context, value order.Order) (order.Order, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return order.Order{}, err
	}
	defer tx.Rollback()

	err = tx.QueryRowContext(ctx, `
		INSERT INTO orders (total_price, status, created_at)
		VALUES ($1, $2, $3)
		RETURNING id, created_at`,
		value.TotalPrice, value.Status, value.CreatedAt,
	).Scan(&value.ID, &value.CreatedAt)
	if err != nil {
		return order.Order{}, err
	}
	value.CreatedAt = value.CreatedAt.UTC()

	for _, item := range value.Items {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO order_items (order_id, name, quantity, price) VALUES ($1, $2, $3, $4)`,
			value.ID, item.Name, item.Quantity, item.Price,
		)
		if err != nil {
			return order.Order{}, err
		}
	}
	for _, change := range value.History {
		if err := insertStatusChange(ctx, tx, value.ID, change); err != nil {
			return order.Order{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return order.Order{}, err
	}
	return value, nil
}

const selectOrders = `
	SELECT o.id, o.total_price, o.status, o.created_at,
		COALESCE((
			SELECT json_agg(json_build_object('name', i.name, 'quantity', i.quantity, 'price', i.price) ORDER BY i.id)
			FROM order_items i WHERE i.order_id = o.id
		), '[]'::json),
		COALESCE((
			SELECT json_agg(json_build_object('status', h.status, 'changed_at', h.changed_at) ORDER BY h.id)
			FROM order_status_history h WHERE h.order_id = o.id
		), '[]'::json)
	FROM orders o`

func (r *OrderRepository) GetByID(ctx context.Context, id int64) (order.Order, error) {
	value, err := scanOrder(r.db.QueryRowContext(ctx, selectOrders+` WHERE o.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return order.Order{}, order.ErrOrderNotFound
	}
	return value, err
}

func (r *OrderRepository) List(ctx context.Context) ([]order.Order, error) {
	rows, err := r.db.QueryContext(ctx, selectOrders+` ORDER BY o.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]order.Order, 0)
	for rows.Next() {
		value, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, value)
	}
	return items, rows.Err()
}

func (r *OrderRepository) Update(ctx context.Context, value order.Order) (order.Order, error) {
	if len(value.History) < 2 {
		return order.Order{}, order.ErrInvalidStatusTransition
	}
	change := value.History[len(value.History)-1]
	previous := value.History[len(value.History)-2]
	if change.Status != value.Status {
		return order.Order{}, order.ErrInvalidStatusTransition
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return order.Order{}, err
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, `
		UPDATE orders SET status = $2 WHERE id = $1 AND status = $3`,
		value.ID, value.Status, previous.Status,
	)
	if err != nil {
		return order.Order{}, err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return order.Order{}, err
	}
	if updated == 0 {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM orders WHERE id = $1)`, value.ID).Scan(&exists); err != nil {
			return order.Order{}, err
		}
		if !exists {
			return order.Order{}, order.ErrOrderNotFound
		}
		return order.Order{}, order.ErrInvalidStatusTransition
	}
	if err := insertStatusChange(ctx, tx, value.ID, change); err != nil {
		return order.Order{}, err
	}
	if err := tx.Commit(); err != nil {
		return order.Order{}, err
	}
	return value, nil
}

func insertStatusChange(ctx context.Context, tx *sql.Tx, id int64, change order.StatusChange) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO order_status_history (order_id, status, changed_at) VALUES ($1, $2, $3)`,
		id, change.Status, change.ChangedAt,
	)
	return err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanOrder(row scanner) (order.Order, error) {
	var value order.Order
	var items, history []byte
	if err := row.Scan(&value.ID, &value.TotalPrice, &value.Status, &value.CreatedAt, &items, &history); err != nil {
		return order.Order{}, err
	}
	if err := json.Unmarshal(items, &value.Items); err != nil {
		return order.Order{}, err
	}
	if err := json.Unmarshal(history, &value.History); err != nil {
		return order.Order{}, err
	}
	value.CreatedAt = value.CreatedAt.UTC()
	for i := range value.History {
		value.History[i].ChangedAt = value.History[i].ChangedAt.UTC()
	}
	return value, nil
}
