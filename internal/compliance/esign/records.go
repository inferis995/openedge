package esign

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"time"
)

// The records of the core and of the other packs that can be signed. The
// HACCP records register themselves (internal/compliance/haccp).

// RecipeContent is a recipe as signed: what it would load.
type RecipeContent struct {
	ID          int           `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Values      []RecipeValue `json:"values"`
}

// RecipeValue is one setpoint of a recipe.
type RecipeValue struct {
	TagID int    `json:"tag_id"`
	Value string `json:"value"`
}

// LoadRecipe reads a recipe's content and author (who last changed it).
func LoadRecipe(ctx context.Context, db *sql.DB, org, id int) (*RecipeContent, int, error) {
	rc := &RecipeContent{ID: id, Values: []RecipeValue{}}
	var desc sql.NullString
	var author sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT name, description, COALESCE(updated_by, created_by) FROM recipes WHERE id = $1 AND org_id = $2`, id, org).
		Scan(&rc.Name, &desc, &author)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	rc.Description = desc.String
	rows, err := db.QueryContext(ctx, `SELECT tag_id, value FROM recipe_values WHERE recipe_id = $1 ORDER BY tag_id`, id)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var v RecipeValue
		if err := rows.Scan(&v.TagID, &v.Value); err != nil {
			return nil, 0, err
		}
		rc.Values = append(rc.Values, v)
	}
	return rc, int(author.Int64), rows.Err()
}

func atoi(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, ErrNotFound
	}
	return n, nil
}

func init() {
	RegisterRecord("recipe", func(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
		n, err := atoi(id)
		if err != nil {
			return nil, 0, err
		}
		rc, author, err := LoadRecipe(ctx, db, org, n)
		if err != nil {
			return nil, 0, err
		}
		return rc, author, nil
	})
	// A generated report: its archive entry and the hash of each file.
	RegisterRecord("report", func(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
		n, err := atoi(id)
		if err != nil {
			return nil, 0, err
		}
		var title string
		var from, to time.Time
		err = db.QueryRowContext(ctx, `SELECT title, period_from, period_to FROM report_archive WHERE id = $1 AND org_id = $2`, n, org).
			Scan(&title, &from, &to)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, ErrNotFound
		}
		if err != nil {
			return nil, 0, err
		}
		type file struct {
			Format string `json:"format"`
			SHA256 string `json:"sha256"`
		}
		content := struct {
			ID    int    `json:"id"`
			Title string `json:"title"`
			From  string `json:"from"`
			To    string `json:"to"`
			Files []file `json:"files"`
		}{ID: n, Title: title, From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339), Files: []file{}}
		rows, err := db.QueryContext(ctx, `SELECT format, content FROM report_files WHERE archive_id = $1 ORDER BY format`, n)
		if err != nil {
			return nil, 0, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var f file
			var b []byte
			if err := rows.Scan(&f.Format, &b); err != nil {
				return nil, 0, err
			}
			sum := sha256.Sum256(b)
			f.SHA256 = hex.EncodeToString(sum[:])
			content.Files = append(content.Files, f)
		}
		return content, 0, rows.Err()
	})
	// A production order or batch, at completion.
	RegisterRecord("production_order", func(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
		n, err := atoi(id)
		if err != nil {
			return nil, 0, err
		}
		c := struct {
			ID       int     `json:"id"`
			Code     string  `json:"code"`
			Item     string  `json:"item"`
			Quantity float64 `json:"quantity"`
			Good     float64 `json:"good_qty"`
			Scrap    float64 `json:"scrap_qty"`
		}{ID: n}
		err = db.QueryRowContext(ctx, `SELECT code, item, quantity, good_qty, scrap_qty FROM production_orders WHERE id = $1 AND org_id = $2`, n, org).
			Scan(&c.Code, &c.Item, &c.Quantity, &c.Good, &c.Scrap)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, ErrNotFound
		}
		return c, 0, err
	})
	RegisterRecord("access_review", func(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
		n, err := atoi(id)
		if err != nil {
			return nil, 0, err
		}
		r, err := GetReview(ctx, db, org, n)
		if err != nil {
			return nil, 0, err
		}
		return ReviewContent(r), 0, nil
	})
}
