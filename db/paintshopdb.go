package db

// Paintshop jobs: one row per painted ship, keyed by the ship's itemID. The row also records the
// typeID the ship had when it was painted, because entity.itemID is AUTO_INCREMENT and a restart
// can hand a destroyed ship's ID to a new item. SweepPaintshopJobs drops rows whose ship is gone,
// repackaged or a different type; boot runs it before any item is created, then every 10 minutes,
// since trash, repackage, reprocess and the market move items without telling anyone.
//
// The table is never dropped and never altered in a way an older build cannot read: the server
// keeps it while the module is removed, and the paint comes back when the module does.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PaintshopRefType is the journal refType of a Paintshop fee. It sits well clear of the stock
// market_reftypes rows (1-62) and the IDs core uses without a row.
const PaintshopRefType = 1310

// PaintshopServiceBit is the station service bit const.stationServicePaintshop (131072).
const PaintshopServiceBit = 131072

// PaintshopJob is one painted ship. An empty LiveryKey is the stock model; a zero paint ID is the
// model's own colour for that slot.
type PaintshopJob struct {
	ItemID      int64
	TypeID      int64
	OwnerID     int64
	LiveryKey   string
	PrimaryID   int64
	SecondaryID int64
	// The emblem: up to three layers, drawn in order like a corporation logo. Each layer is a
	// LayerShape graphic (415-577, 0 for none) and a paint tinting it (0 for the shape's own white).
	EmblemShape [PaintshopEmblemLayers]int64
	EmblemColor [PaintshopEmblemLayers]int64
	PaidISK     float64
	Updated     int64 // unix seconds
}

// PaintshopEmblemLayers is how many layers an emblem has, as many as a corporation logo.
const PaintshopEmblemLayers = 3

// HasEmblem reports whether any emblem layer has a shape.
func (j PaintshopJob) HasEmblem() bool {
	for _, s := range j.EmblemShape {
		if s != 0 {
			return true
		}
	}
	return false
}

// IsStock reports whether the job changes nothing (and so needs no row).
func (j PaintshopJob) IsStock() bool {
	return j.LiveryKey == "" && j.PrimaryID == 0 && j.SecondaryID == 0 && !j.HasEmblem()
}

const paintshopTableDDL = `paintshop_jobs (
	itemID      BIGINT NOT NULL,
	typeID      BIGINT NOT NULL,
	ownerID     BIGINT NOT NULL DEFAULT 0,
	liveryKey   VARCHAR(200) NOT NULL DEFAULT '',
	primaryID   INT NOT NULL DEFAULT 0,
	secondaryID INT NOT NULL DEFAULT 0,
	emblemShape INT NOT NULL DEFAULT 0,
	emblemColor INT NOT NULL DEFAULT 0,
	emblemShape2 INT NOT NULL DEFAULT 0,
	emblemColor2 INT NOT NULL DEFAULT 0,
	emblemShape3 INT NOT NULL DEFAULT 0,
	emblemColor3 INT NOT NULL DEFAULT 0,
	paidISK     DOUBLE NOT NULL DEFAULT 0,
	updated     BIGINT NOT NULL DEFAULT 0,
	PRIMARY KEY (itemID)
) ENGINE=InnoDB`

// PaintshopTableDefinition returns the table definition (the part after CREATE TABLE), for tests
// that shadow it with a TEMPORARY table.
func PaintshopTableDefinition() string { return paintshopTableDDL }

// EnsurePaintshopTables creates paintshop_jobs and the journal refType row. Called at boot.
func EnsurePaintshopTables(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+paintshopTableDDL); err != nil {
		return fmt.Errorf("EnsurePaintshopTables: %w", err)
	}
	// The emblem columns came later. Adding columns with defaults keeps the table readable by
	// older builds, which select their columns by name.
	if _, err := db.ExecContext(ctx, `ALTER TABLE paintshop_jobs
		ADD COLUMN IF NOT EXISTS emblemShape INT NOT NULL DEFAULT 0 AFTER secondaryID,
		ADD COLUMN IF NOT EXISTS emblemColor INT NOT NULL DEFAULT 0 AFTER emblemShape,
		ADD COLUMN IF NOT EXISTS emblemShape2 INT NOT NULL DEFAULT 0 AFTER emblemColor,
		ADD COLUMN IF NOT EXISTS emblemColor2 INT NOT NULL DEFAULT 0 AFTER emblemShape2,
		ADD COLUMN IF NOT EXISTS emblemShape3 INT NOT NULL DEFAULT 0 AFTER emblemColor2,
		ADD COLUMN IF NOT EXISTS emblemColor3 INT NOT NULL DEFAULT 0 AFTER emblemShape3`); err != nil {
		return fmt.Errorf("EnsurePaintshopTables: emblem columns: %w", err)
	}
	// The client journal drops entries whose refType it was not told about (account.GetRefTypes
	// serves this table), so the fee needs its row.
	if _, err := db.ExecContext(ctx,
		`INSERT IGNORE INTO market_reftypes (refTypeID, refTypeText, description) VALUES (?, ?, ?)`,
		PaintshopRefType, "Paintshop Fee", "Ship livery and paint at a station Paintshop"); err != nil {
		return fmt.Errorf("EnsurePaintshopTables: refType: %w", err)
	}
	return nil
}

// LoadPaintshopJobs reads every row.
func LoadPaintshopJobs(ctx context.Context, db DBTX) ([]PaintshopJob, error) {
	rows, err := db.QueryContext(ctx, `SELECT itemID, typeID, ownerID, liveryKey, primaryID, secondaryID, emblemShape, emblemColor, emblemShape2, emblemColor2, emblemShape3, emblemColor3, paidISK, updated
		FROM paintshop_jobs`)
	if err != nil {
		return nil, fmt.Errorf("LoadPaintshopJobs: %w", err)
	}
	defer rows.Close()
	var out []PaintshopJob
	for rows.Next() {
		var j PaintshopJob
		if err := rows.Scan(&j.ItemID, &j.TypeID, &j.OwnerID, &j.LiveryKey, &j.PrimaryID, &j.SecondaryID, &j.EmblemShape[0], &j.EmblemColor[0], &j.EmblemShape[1], &j.EmblemColor[1],
			&j.EmblemShape[2], &j.EmblemColor[2], &j.PaidISK, &j.Updated); err != nil {
			return nil, fmt.Errorf("LoadPaintshopJobs: %w", err)
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// GetPaintshopJob reads one row; nil when the ship has none.
func GetPaintshopJob(ctx context.Context, db DBTX, itemID int64) (*PaintshopJob, error) {
	var j PaintshopJob
	err := db.QueryRowContext(ctx, `SELECT itemID, typeID, ownerID, liveryKey, primaryID, secondaryID, emblemShape, emblemColor, emblemShape2, emblemColor2, emblemShape3, emblemColor3, paidISK, updated
		FROM paintshop_jobs WHERE itemID = ?`, itemID).
		Scan(&j.ItemID, &j.TypeID, &j.OwnerID, &j.LiveryKey, &j.PrimaryID, &j.SecondaryID, &j.EmblemShape[0], &j.EmblemColor[0], &j.EmblemShape[1], &j.EmblemColor[1],
			&j.EmblemShape[2], &j.EmblemColor[2], &j.PaidISK, &j.Updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("GetPaintshopJob: %w", err)
	}
	return &j, nil
}

// SavePaintshopJob writes j, or deletes the row when j is stock. Updated is set to now when zero.
func SavePaintshopJob(ctx context.Context, db DBTX, j PaintshopJob) error {
	if j.IsStock() {
		return DeletePaintshopJob(ctx, db, j.ItemID)
	}
	if j.Updated == 0 {
		j.Updated = time.Now().Unix()
	}
	_, err := db.ExecContext(ctx, `INSERT INTO paintshop_jobs
		(itemID, typeID, ownerID, liveryKey, primaryID, secondaryID, emblemShape, emblemColor,
		 emblemShape2, emblemColor2, emblemShape3, emblemColor3, paidISK, updated)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE typeID = VALUES(typeID), ownerID = VALUES(ownerID),
		  liveryKey = VALUES(liveryKey), primaryID = VALUES(primaryID), secondaryID = VALUES(secondaryID),
		  emblemShape = VALUES(emblemShape), emblemColor = VALUES(emblemColor),
		  emblemShape2 = VALUES(emblemShape2), emblemColor2 = VALUES(emblemColor2),
		  emblemShape3 = VALUES(emblemShape3), emblemColor3 = VALUES(emblemColor3), paidISK = VALUES(paidISK), updated = VALUES(updated)`,
		j.ItemID, j.TypeID, j.OwnerID, j.LiveryKey, j.PrimaryID, j.SecondaryID, j.EmblemShape[0], j.EmblemColor[0],
		j.EmblemShape[1], j.EmblemColor[1], j.EmblemShape[2], j.EmblemColor[2], j.PaidISK, j.Updated)
	if err != nil {
		return fmt.Errorf("SavePaintshopJob: %w", err)
	}
	return nil
}

// DeletePaintshopJob removes a ship's row, if any.
func DeletePaintshopJob(ctx context.Context, db DBTX, itemID int64) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM paintshop_jobs WHERE itemID = ?`, itemID); err != nil {
		return fmt.Errorf("DeletePaintshopJob: %w", err)
	}
	return nil
}

// SweepPaintshopJobs deletes rows whose ship no longer exists, is no longer assembled
// (singleton 0: repackaged), or now has another typeID (the itemID was reused). It returns the
// deleted itemIDs so the caller can drop them from its cache.
func SweepPaintshopJobs(ctx context.Context, db DBTX) ([]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT j.itemID FROM paintshop_jobs j
		LEFT JOIN entity e ON e.itemID = j.itemID
		WHERE e.itemID IS NULL OR e.singleton = 0 OR e.typeID <> j.typeID`)
	if err != nil {
		return nil, fmt.Errorf("SweepPaintshopJobs: %w", err)
	}
	var stale []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, fmt.Errorf("SweepPaintshopJobs: %w", err)
		}
		stale = append(stale, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("SweepPaintshopJobs: %w", err)
	}
	for start := 0; start < len(stale); start += 500 {
		end := start + 500
		if end > len(stale) {
			end = len(stale)
		}
		batch := stale[start:end]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		q := `DELETE FROM paintshop_jobs WHERE itemID IN (?` + strings.Repeat(",?", len(batch)-1) + `)`
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			return stale[:start], fmt.Errorf("SweepPaintshopJobs: %w", err)
		}
	}
	return stale, nil
}

// PaintshopShip is what Apply needs to know about a ship.
type PaintshopShip struct {
	ItemID     int64
	TypeID     int64
	OwnerID    int64
	LocationID int64
	Flag       int64
	Singleton  bool
	GroupID    int64
	CategoryID int64
	TypeName   string
	URL3D      string // the type's stock model, '' when it has none
}

// GetPaintshopShip reads a ship item with its type, group, category and stock model; nil when the
// item does not exist.
func GetPaintshopShip(ctx context.Context, db DBTX, itemID int64) (*PaintshopShip, error) {
	var s PaintshopShip
	var singleton int64
	var url sql.NullString
	err := db.QueryRowContext(ctx, `SELECT e.itemID, e.typeID, e.ownerID, e.locationID, e.flag, e.singleton,
		  t.groupID, g.categoryID, t.typeName, gr.url3D
		FROM entity e
		JOIN invtypes t ON t.typeID = e.typeID
		JOIN invgroups g ON g.groupID = t.groupID
		LEFT JOIN evegraphics gr ON gr.graphicID = t.graphicID
		WHERE e.itemID = ?`, itemID).
		Scan(&s.ItemID, &s.TypeID, &s.OwnerID, &s.LocationID, &s.Flag, &singleton,
			&s.GroupID, &s.CategoryID, &s.TypeName, &url)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("GetPaintshopShip: %w", err)
	}
	s.Singleton = singleton != 0
	s.URL3D = url.String
	return &s, nil
}

// PaintshopJobRow is a job with names, for the admin page.
type PaintshopJobRow struct {
	PaintshopJob
	OwnerName  string
	ShipName   string
	TypeName   string
	LocationID int64
}

// ListPaintshopJobs lists the newest jobs first, at most limit.
func ListPaintshopJobs(ctx context.Context, db DBTX, limit int) ([]PaintshopJobRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT j.itemID, j.typeID, j.ownerID, j.liveryKey, j.primaryID, j.secondaryID,
		  j.emblemShape, j.emblemColor, j.emblemShape2, j.emblemColor2, j.emblemShape3, j.emblemColor3, j.paidISK, j.updated, COALESCE(o.itemName, ''), COALESCE(e.itemName, ''), COALESCE(t.typeName, ''),
		  COALESCE(e.locationID, 0)
		FROM paintshop_jobs j
		LEFT JOIN entity e ON e.itemID = j.itemID
		LEFT JOIN entity o ON o.itemID = j.ownerID
		LEFT JOIN invtypes t ON t.typeID = j.typeID
		ORDER BY j.updated DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("ListPaintshopJobs: %w", err)
	}
	defer rows.Close()
	var out []PaintshopJobRow
	for rows.Next() {
		var r PaintshopJobRow
		if err := rows.Scan(&r.ItemID, &r.TypeID, &r.OwnerID, &r.LiveryKey, &r.PrimaryID, &r.SecondaryID,
			&r.EmblemShape[0], &r.EmblemColor[0], &r.EmblemShape[1], &r.EmblemColor[1],
			&r.EmblemShape[2], &r.EmblemColor[2], &r.PaidISK, &r.Updated, &r.OwnerName, &r.ShipName, &r.TypeName, &r.LocationID); err != nil {
			return nil, fmt.Errorf("ListPaintshopJobs: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountPaintshopStations counts stations whose operation offers the Paintshop service, and the
// total, the way GetStationItemBits builds the service mask.
func CountPaintshopStations(ctx context.Context, db DBTX) (flagged, total int64, err error) {
	err = db.QueryRowContext(ctx, `SELECT
		  COUNT(*),
		  COALESCE(SUM(EXISTS (SELECT 1 FROM staOperationServices o
		    WHERE o.operationID = s.operationID AND o.serviceID = ?)), 0)
		FROM staStations s`, PaintshopServiceBit).Scan(&total, &flagged)
	if err != nil {
		return 0, 0, fmt.Errorf("CountPaintshopStations: %w", err)
	}
	return flagged, total, nil
}
