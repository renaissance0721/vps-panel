package server

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func TestServerCategories(t *testing.T) {
	s, db := newTestService(t)
	ctx := t.Context()
	a, err := s.SaveCategory(ctx, 0, " A ")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.SaveCategory(ctx, 0, "B")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveCategory(ctx, 0, "a"); !errors.Is(err, ErrCategoryConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	created, err := s.CreateWithSettings(ctx, CreateServerInput{Name: "test", CategoryIDs: []int64{b.ID, a.ID, a.ID}})
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{a.ID, b.ID}
	if !reflect.DeepEqual(created.CategoryIDs, want) {
		t.Fatalf("created IDs: %v", created.CategoryIDs)
	}
	listed, err := s.List(ctx)
	if err != nil || len(listed) != 1 || !reflect.DeepEqual(listed[0].CategoryIDs, want) {
		t.Fatalf("list: %v %v", listed, err)
	}
	updated, err := s.UpdateCategories(ctx, created.ID, []int64{b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if updated.DesiredStateVersion != created.DesiredStateVersion {
		t.Fatal("category change altered desired state")
	}
	if _, err := s.UpdateCategories(ctx, created.ID, []int64{9999}); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("invalid assignment: %v", err)
	}
	got, err := s.Get(ctx, created.ID)
	if err != nil || !reflect.DeepEqual(got.CategoryIDs, []int64{b.ID}) {
		t.Fatalf("rollback: %v %v", got.CategoryIDs, err)
	}
	if err := s.DeleteCategory(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(ctx, created.ID)
	if err != nil || !reflect.DeepEqual(got.CategoryIDs, []int64{}) {
		t.Fatalf("cascade: %v %v", got.CategoryIDs, err)
	}
	var operations int
	if err := db.QueryRow(`SELECT COUNT(*) FROM configuration_operations WHERE server_id = ?`, created.ID).Scan(&operations); err != nil || operations != 0 {
		t.Fatalf("operations: %d %v", operations, err)
	}
	ids := []int64{a.ID}
	for i := 0; i < 99; i++ {
		c, err := s.SaveCategory(ctx, 0, fmt.Sprintf("category-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	if _, err := s.SaveCategory(ctx, 0, "overflow"); !errors.Is(err, ErrCategoryLimit) {
		t.Fatalf("global limit: %v", err)
	}
	if _, err := s.UpdateCategories(ctx, created.ID, ids[:33]); !errors.Is(err, ErrCategoryLimit) {
		t.Fatalf("assignment limit: %v", err)
	}
}
