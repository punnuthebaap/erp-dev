package imports

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Context is what an importer needs beyond the row itself: where the data is
// landing, and the lookup caches that turn human-typed names ("VIII", "A") into
// ids without a query per row.
type Context struct {
	BranchID  uuid.UUID
	SessionID uuid.UUID

	// Resolved lazily by the importer on first use and reused for the whole file.
	// A 5,000-row student import would otherwise issue 10,000 lookup queries.
	cache map[string]map[string]uuid.UUID
}

func NewContext(branchID, sessionID uuid.UUID) *Context {
	return &Context{
		BranchID:  branchID,
		SessionID: sessionID,
		cache:     map[string]map[string]uuid.UUID{},
	}
}

func (c *Context) Cached(bucket, key string) (uuid.UUID, bool) {
	m, ok := c.cache[bucket]
	if !ok {
		return uuid.Nil, false
	}
	id, ok := m[strings.ToLower(key)]
	return id, ok
}

func (c *Context) Cache(bucket, key string, id uuid.UUID) {
	if _, ok := c.cache[bucket]; !ok {
		c.cache[bucket] = map[string]uuid.UUID{}
	}
	c.cache[bucket][strings.ToLower(key)] = id
}

// Importer is everything a module must supply to become bulk-importable.
// Registering one is the whole cost of adding an entity to the engine.
type Importer interface {
	Entity() string
	Columns() []Column

	// Validate turns a raw row into a normalised one, or returns per-cell errors.
	// It may query (to resolve a class name to an id) but must not write.
	Validate(ctx context.Context, tx pgx.Tx, ic *Context, raw map[string]string) (map[string]any, []RowError)

	// Commit writes one validated row. It upserts on the entity's natural key, so
	// re-uploading a corrected file updates rather than duplicating.
	Commit(ctx context.Context, tx pgx.Tx, ic *Context, norm map[string]any) (uuid.UUID, string, error)
}

type Registry struct{ importers map[string]Importer }

func NewRegistry(list ...Importer) *Registry {
	r := &Registry{importers: map[string]Importer{}}
	for _, i := range list {
		r.importers[i.Entity()] = i
	}
	return r
}

func (r *Registry) Get(entity string) (Importer, bool) {
	i, ok := r.importers[entity]
	return i, ok
}

func (r *Registry) Entities() []string {
	out := make([]string, 0, len(r.importers))
	for k := range r.importers {
		out = append(out, k)
	}
	return out
}

// ─── shared cell helpers ─────────────────────────────────────────────────────
//
// Every importer needs these and they must behave identically across entities,
// otherwise "31/02/2015" is an error in one file and silently accepted in another.

var phoneRe = regexp.MustCompile(`^[0-9]{10,15}$`)

func Required(raw map[string]string, col string, errs *[]RowError) string {
	v := strings.TrimSpace(raw[col])
	if v == "" {
		*errs = append(*errs, RowError{Column: col, Message: "is required"})
	}
	return v
}

func Optional(raw map[string]string, col string) string {
	return strings.TrimSpace(raw[col])
}

// ParseDate accepts the formats Indian schools actually produce. Excel exports
// dd/mm/yyyy, government portals emit yyyy-mm-dd, and hand-typed files use dashes
// or dots interchangeably.
func ParseDate(raw map[string]string, col string, required bool, errs *[]RowError) string {
	v := strings.TrimSpace(raw[col])
	if v == "" {
		if required {
			*errs = append(*errs, RowError{Column: col, Message: "is required"})
		}
		return ""
	}

	for _, layout := range []string{
		"2006-01-02", "02/01/2006", "02-01-2006", "02.01.2006",
		"2/1/2006", "01/02/2006 15:04:05", "2006/01/02",
	} {
		if t, err := time.Parse(layout, v); err == nil {
			// A date far in the future is nearly always dd/mm vs mm/dd confusion.
			if t.After(time.Now().AddDate(1, 0, 0)) {
				*errs = append(*errs, RowError{Column: col,
					Message: fmt.Sprintf("%q is in the future — check the day/month order", v)})
				return ""
			}
			return t.Format("2006-01-02")
		}
	}
	*errs = append(*errs, RowError{Column: col,
		Message: fmt.Sprintf("%q is not a valid date — use DD/MM/YYYY or YYYY-MM-DD", v)})
	return ""
}

func ParseEnum(raw map[string]string, col string, allowed []string, required bool, errs *[]RowError) string {
	v := strings.ToLower(strings.TrimSpace(raw[col]))
	if v == "" {
		if required {
			*errs = append(*errs, RowError{Column: col, Message: "is required"})
		}
		return ""
	}
	// Schools write "M"/"F" as often as "male"/"female".
	switch v {
	case "m":
		v = "male"
	case "f":
		v = "female"
	}
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	*errs = append(*errs, RowError{Column: col,
		Message: fmt.Sprintf("%q is not valid — use one of: %s", raw[col], strings.Join(allowed, ", "))})
	return ""
}

func ParsePhone(raw map[string]string, col string, required bool, errs *[]RowError) string {
	v := strings.TrimSpace(raw[col])
	if v == "" {
		if required {
			*errs = append(*errs, RowError{Column: col, Message: "is required"})
		}
		return ""
	}
	// Strip the decoration spreadsheets add: +91, spaces, dashes, brackets.
	cleaned := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "+91", "").Replace(v)
	if !phoneRe.MatchString(cleaned) {
		*errs = append(*errs, RowError{Column: col,
			Message: fmt.Sprintf("%q is not a valid phone number", v)})
		return ""
	}
	return cleaned
}

func ParseInt(raw map[string]string, col string, required bool, errs *[]RowError) (int, bool) {
	v := strings.TrimSpace(raw[col])
	if v == "" {
		if required {
			*errs = append(*errs, RowError{Column: col, Message: "is required"})
		}
		return 0, false
	}
	// Excel turns integers into "8.0" when a column is formatted as a number.
	v = strings.TrimSuffix(v, ".0")
	n, err := strconv.Atoi(v)
	if err != nil {
		*errs = append(*errs, RowError{Column: col,
			Message: fmt.Sprintf("%q is not a whole number", raw[col])})
		return 0, false
	}
	return n, true
}

func ParseEmail(raw map[string]string, col string, errs *[]RowError) string {
	v := strings.TrimSpace(strings.ToLower(raw[col]))
	if v == "" {
		return ""
	}
	if !strings.Contains(v, "@") || !strings.Contains(v[strings.Index(v, "@"):], ".") {
		*errs = append(*errs, RowError{Column: col,
			Message: fmt.Sprintf("%q is not a valid email address", raw[col])})
		return ""
	}
	return v
}
