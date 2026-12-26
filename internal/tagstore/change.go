package tagstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The changes to a tag that is there already: core-api's work, no driver makes
// any.

// Merge applies a JSON object to a tag: the fields it has replace the tag's,
// the others stay. A field no tag has is an error, whatever its case: a
// misspelled one used to be dropped in silence, and the person was told the
// change was saved. rev, when the object has it, is the revision the change
// was made on.
func Merge(t *models.Tag, body []byte) (rev int, err error) {
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(body, &fields); err != nil {
		return 0, invalid("the body is not a JSON object: %v", err)
	}
	names := models.TagColumnNames()
	for f := range fields {
		if !slices.Contains(names, f) {
			return 0, unknown(f)
		}
	}
	if raw, ok := fields["rev"]; ok {
		if err = json.Unmarshal(raw, &rev); err != nil {
			return 0, invalid("rev is a number")
		}
	}
	for _, c := range append(slices.Clone(serverColumns), forceColumns...) {
		delete(fields, c)
	}
	// Unmarshal writes into the number, the map or the list that is already
	// there, which the tag shares with the row it was copied from.
	set := make([]string, 0, len(fields))
	for f := range fields {
		set = append(set, f)
	}
	dest, err := models.TagValues(t, set)
	if err != nil {
		return 0, err
	}
	for _, d := range dest {
		switch v := reflect.ValueOf(d).Elem(); v.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice:
			v.SetZero()
		}
	}
	clean, err := json.Marshal(fields)
	if err != nil {
		return 0, invalid("%v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(clean))
	dec.DisallowUnknownFields()
	if err := dec.Decode(t); err != nil && !errors.Is(err, io.EOF) {
		return 0, InvalidError{explain(err)}
	}
	return rev, nil
}

// explain turns the decoder's words into a person's.
func explain(err error) error {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return models.BadField(te.Field, models.FieldInvalid, "%s cannot be %s", te.Field, te.Value)
	}
	return errors.New(strings.TrimPrefix(err.Error(), "json: "))
}

func unknown(field string) error {
	names := models.TagColumnNames(append(slices.Clone(serverColumns), forceColumns...)...)
	sort.Strings(names)
	return invalid("a tag has no field %q (it has %s)", field, strings.Join(names, ", "))
}

// Update checks a tag and writes the columns that differ from old, the row as
// it was read with GetForUpdate. Nothing to change is not an error.
func Update(ctx context.Context, db DB, old, t *models.Tag) error {
	if err := Check(t); err != nil {
		return err
	}
	if t.Alias != old.Alias || t.GatewayID != old.GatewayID {
		if err := freeAlias(ctx, db, t); err != nil {
			return err
		}
	}
	return update(ctx, db, old, t)
}

func update(ctx context.Context, db DB, old, t *models.Tag) error {
	cols := Changed(old, t)
	if len(cols) == 0 {
		return nil
	}
	args, err := models.TagValues(t, cols)
	if err != nil {
		return err
	}
	set := make([]string, len(cols))
	for i, c := range cols {
		set[i] = fmt.Sprintf("%s = $%d", c, i+1)
	}
	args = append(args, old.ID)
	return models.ScanTag(db.QueryRowContext(ctx, `UPDATE tags SET `+strings.Join(set, ", ")+
		fmt.Sprintf(` WHERE id = $%d RETURNING `, len(args))+models.TagColumns(""), args...), t)
}

// Changed is the columns in which two rows of a tag differ.
func Changed(a, b *models.Tag) []string {
	names := models.TagColumnNames(serverColumns...)
	av, _ := models.TagValues(a, names)
	bv, _ := models.TagValues(b, names)
	var out []string
	for i, n := range names {
		x, _ := json.Marshal(av[i])
		y, _ := json.Marshal(bv[i])
		if !bytes.Equal(x, y) {
			out = append(out, n)
		}
	}
	return out
}
