package db

import (
	"context"
	"database/sql"
	"os"
	"sort"
	"testing"

	_ "github.com/go-sql-driver/mysql"
)

// TestPaintshopJobsSQL drives save, load, delete and the stale sweep against a real
// MySQL/MariaDB; skipped unless GURIMOON_TEST_DSN is set. Safe on a live database: one pinned
// connection, paintshop_jobs and entity shadowed by session TEMPORARY tables.
func TestPaintshopJobsSQL(t *testing.T) {
	dsn := os.Getenv("GURIMOON_TEST_DSN")
	if dsn == "" {
		t.Skip("GURIMOON_TEST_DSN not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := context.Background()

	for _, q := range []string{
		`CREATE TEMPORARY TABLE ` + PaintshopTableDefinition(),
		`CREATE TEMPORARY TABLE entity (itemID BIGINT PRIMARY KEY, typeID BIGINT NOT NULL, singleton INT NOT NULL DEFAULT 0)`,
		// 1 alive and assembled; 2 repackaged; 3 gone; 4 itemID reused by another type.
		`INSERT INTO entity VALUES (1, 587, 1), (2, 587, 0), (4, 34, 0)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for id := int64(1); id <= 4; id++ {
		if err := SavePaintshopJob(ctx, db, PaintshopJob{ItemID: id, TypeID: 587, OwnerID: 9, PrimaryID: 671}); err != nil {
			t.Fatal(err)
		}
	}
	// A stock job is no row at all.
	if err := SavePaintshopJob(ctx, db, PaintshopJob{ItemID: 5, TypeID: 587}); err != nil {
		t.Fatal(err)
	}
	if j, err := GetPaintshopJob(ctx, db, 5); err != nil || j != nil {
		t.Fatalf("stock job stored: %+v, %v", j, err)
	}

	stale, err := SweepPaintshopJobs(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(stale, func(i, j int) bool { return stale[i] < stale[j] })
	if len(stale) != 3 || stale[0] != 2 || stale[1] != 3 || stale[2] != 4 {
		t.Fatalf("swept %v, want [2 3 4]", stale)
	}
	jobs, err := LoadPaintshopJobs(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].ItemID != 1 || jobs[0].PrimaryID != 671 || jobs[0].Updated == 0 {
		t.Fatalf("left %+v, want ship 1 only", jobs)
	}

	// An emblem alone is a job, and its columns round-trip.
	em := PaintshopJob{ItemID: 1, TypeID: 587, EmblemShape: [3]int64{0, 0, 420}, EmblemColor: [3]int64{0, 0, 672}}
	if err := SavePaintshopJob(ctx, db, em); err != nil {
		t.Fatal(err)
	}
	if j, err := GetPaintshopJob(ctx, db, 1); err != nil || j == nil || j.EmblemShape != em.EmblemShape || j.EmblemColor != em.EmblemColor || j.PrimaryID != 0 {
		t.Fatalf("emblem job read back as %+v, %v", j, err)
	}

	// Saving stock over a painted ship removes its row.
	if err := SavePaintshopJob(ctx, db, PaintshopJob{ItemID: 1, TypeID: 587}); err != nil {
		t.Fatal(err)
	}
	if j, _ := GetPaintshopJob(ctx, db, 1); j != nil {
		t.Fatalf("reset ship still has %+v", j)
	}
}
