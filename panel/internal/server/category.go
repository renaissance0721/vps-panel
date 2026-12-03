package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

var (
	ErrInvalidCategory  = errors.New("invalid category")
	ErrCategoryConflict = errors.New("category name already exists")
	ErrCategoryLimit    = errors.New("category limit exceeded")
	ErrCategoryNotFound = errors.New("category not found")
)

type Category struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	SortOrder int64  `json:"sort_order"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

func categoryName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 40 {
		return "", ErrInvalidCategory
	}
	return name, nil
}

func (s *Service) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, sort_order, created_at, updated_at FROM server_categories ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Category{}
	for rows.Next() {
		var v Category
		if err := rows.Scan(&v.ID, &v.Name, &v.SortOrder, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func (s *Service) SaveCategory(ctx context.Context, id int64, name string) (Category, error) {
	name, err := categoryName(name)
	if err != nil {
		return Category{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Category{}, err
	}
	defer tx.Rollback()
	if id != 0 {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM server_categories WHERE id = ?`, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			return Category{}, ErrCategoryNotFound
		} else if err != nil {
			return Category{}, err
		}
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM server_categories WHERE name = ? COLLATE NOCASE AND id != ?`, name, id).Scan(&count); err != nil {
		return Category{}, err
	}
	if count != 0 {
		return Category{}, ErrCategoryConflict
	}
	now := s.now().Unix()
	if id == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM server_categories`).Scan(&count); err != nil {
			return Category{}, err
		}
		if count >= 100 {
			return Category{}, ErrCategoryLimit
		}
		var maxOrder int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM server_categories`).Scan(&maxOrder); err != nil {
			return Category{}, err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO server_categories(name, sort_order, created_at, updated_at) VALUES (?, ?, ?, ?)`, name, maxOrder+1, now, now)
		if err != nil {
			return Category{}, err
		}
		id, err = result.LastInsertId()
		if err != nil {
			return Category{}, err
		}
	} else if _, err := tx.ExecContext(ctx, `UPDATE server_categories SET name = ?, updated_at = ? WHERE id = ?`, name, now, id); err != nil {
		return Category{}, err
	}
	var value Category
	if err := tx.QueryRowContext(ctx, `SELECT id, name, sort_order, created_at, updated_at FROM server_categories WHERE id = ?`, id).Scan(&value.ID, &value.Name, &value.SortOrder, &value.CreatedAt, &value.UpdatedAt); err != nil {
		return Category{}, err
	}
	if err := tx.Commit(); err != nil {
		return Category{}, err
	}
	return value, nil
}

func (s *Service) ReorderCategories(ctx context.Context, ids []int64) ([]Category, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM server_categories`)
	if err != nil {
		return nil, err
	}
	existing := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		existing[id] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	if len(ids) != len(existing) {
		return nil, ErrInvalidCategory
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] || !existing[id] {
			return nil, ErrInvalidCategory
		}
		seen[id] = true
	}
	now := s.now().Unix()
	for index, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE server_categories SET sort_order = ?, updated_at = ? WHERE id = ?`, int64(index+1), now, id); err != nil {
			return nil, err
		}
	}
	orderedRows, err := tx.QueryContext(ctx, `SELECT id, name, sort_order, created_at, updated_at FROM server_categories ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer orderedRows.Close()
	values := []Category{}
	for orderedRows.Next() {
		var v Category
		if err := orderedRows.Scan(&v.ID, &v.Name, &v.SortOrder, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	if err := orderedRows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return values, nil
}

func (s *Service) DeleteCategory(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM server_categories WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrCategoryNotFound
	}
	return nil
}

func replaceCategories(ctx context.Context, tx *sql.Tx, serverID int64, ids []int64, now int64) ([]int64, error) {
	unique := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, ErrInvalidCategory
		}
		unique[id] = true
	}
	if len(unique) > 32 {
		return nil, ErrCategoryLimit
	}
	values := make([]int64, 0, len(unique))
	for id := range unique {
		values = append(values, id)
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	for _, id := range values {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM server_categories WHERE id = ?`, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			return nil, ErrCategoryNotFound
		} else if err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM server_category_assignments WHERE server_id = ?`, serverID); err != nil {
		return nil, err
	}
	for _, id := range values {
		if _, err := tx.ExecContext(ctx, `INSERT INTO server_category_assignments(server_id, category_id, created_at) VALUES (?, ?, ?)`, serverID, id, now); err != nil {
			return nil, err
		}
	}
	return values, nil
}

func (s *Service) UpdateCategories(ctx context.Context, id int64, ids []int64) (Server, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Server{}, err
	}
	defer tx.Rollback()
	var archived sql.NullInt64
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT archived_at, decommission_status FROM servers WHERE id = ?`, id).Scan(&archived, &status); errors.Is(err, sql.ErrNoRows) {
		return Server{}, ErrNotFound
	} else if err != nil {
		return Server{}, err
	}
	if archived.Valid {
		return Server{}, ErrNotFound
	}
	if status != "" {
		return Server{}, ErrDecommissioning
	}
	if _, err := replaceCategories(ctx, tx, id, ids, s.now().Unix()); err != nil {
		return Server{}, err
	}
	if err := tx.Commit(); err != nil {
		return Server{}, err
	}
	return s.Get(ctx, id)
}

func (s *Service) loadCategories(ctx context.Context, values []Server) error {
	if len(values) == 0 {
		return nil
	}
	positions := make(map[int64]int, len(values))
	placeholders := make([]string, len(values))
	args := make([]any, len(values))
	for i := range values {
		values[i].CategoryIDs = []int64{}
		positions[values[i].ID] = i
		placeholders[i] = "?"
		args[i] = values[i].ID
	}
	rows, err := s.db.QueryContext(ctx, `SELECT server_id, category_id FROM server_category_assignments WHERE server_id IN (`+strings.Join(placeholders, ",")+`) ORDER BY category_id`, args...)
	if err != nil {
		return fmt.Errorf("load server categories: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var serverID, categoryID int64
		if err := rows.Scan(&serverID, &categoryID); err != nil {
			return err
		}
		i := positions[serverID]
		values[i].CategoryIDs = append(values[i].CategoryIDs, categoryID)
	}
	return rows.Err()
}
