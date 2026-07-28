package imports

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/xuri/excelize/v2"
)

var (
	ErrEmptyFile     = errors.New("the file has no data rows")
	ErrNoHeader      = errors.New("the first row must be a header row")
	ErrTooManyRows   = fmt.Errorf("more than %d rows", MaxRows)
	ErrUnsupportedFT = errors.New("unsupported file type: use .csv or .xlsx")
)

// ParsedRow keeps the spreadsheet line number so every error message can point
// at the row the user sees in Excel. Line 1 is the header, so data starts at 2.
type ParsedRow struct {
	Number int
	Values map[string]string
}

// Parse reads CSV or XLSX into normalised rows keyed by header name.
//
// Headers are lower-cased and spaces become underscores, so "First Name",
// "first name" and "first_name" all land on the same key. Schools hand-edit these
// files constantly and header casing is the single most common reason an import
// would otherwise fail wholesale.
func Parse(filename string, r io.Reader) ([]ParsedRow, error) {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".csv"):
		return parseCSV(r)
	case strings.HasSuffix(lower, ".xlsx"), strings.HasSuffix(lower, ".xlsm"):
		return parseXLSX(r)
	default:
		return nil, ErrUnsupportedFT
	}
}

func normaliseHeader(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	h = strings.ReplaceAll(h, " ", "_")
	h = strings.ReplaceAll(h, "-", "_")
	// Excel writes a UTF-8 BOM at the start of CSVs it saves, which would
	// otherwise make the first column name unmatchable. Written as an escape
	// because a literal BOM in Go source is a compile error.
	return strings.TrimPrefix(h, string(rune(0xFEFF)))
}

func buildRow(headers, record []string, number int) ParsedRow {
	values := make(map[string]string, len(headers))
	for i, h := range headers {
		if h == "" {
			continue
		}
		v := ""
		if i < len(record) {
			v = strings.TrimSpace(record[i])
		}
		values[h] = v
	}
	return ParsedRow{Number: number, Values: values}
}

func isBlank(values map[string]string) bool {
	for _, v := range values {
		if v != "" {
			return false
		}
	}
	return true
}

func parseCSV(r io.Reader) ([]ParsedRow, error) {
	cr := csv.NewReader(r)
	// Rows in the wild have ragged trailing commas; the per-row validation will
	// catch anything genuinely missing.
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	head, err := cr.Read()
	if err == io.EOF {
		return nil, ErrNoHeader
	}
	if err != nil {
		return nil, err
	}
	headers := make([]string, len(head))
	for i, h := range head {
		headers[i] = normaliseHeader(h)
	}

	rows := []ParsedRow{}
	line := 1
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", line+1, err)
		}
		line++

		row := buildRow(headers, rec, line)
		// Trailing blank lines are extremely common in exported spreadsheets and
		// should not be reported as invalid rows.
		if isBlank(row.Values) {
			continue
		}
		rows = append(rows, row)
		if len(rows) > MaxRows {
			return nil, ErrTooManyRows
		}
	}
	if len(rows) == 0 {
		return nil, ErrEmptyFile
	}
	return rows, nil
}

func parseXLSX(r io.Reader) ([]ParsedRow, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, fmt.Errorf("could not read the spreadsheet: %w", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, ErrEmptyFile
	}

	// Only the first sheet. Schools routinely leave instruction or lookup sheets
	// alongside the data; silently merging them would be worse than ignoring them.
	records, err := f.GetRows(sheets[0])
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrNoHeader
	}

	headers := make([]string, len(records[0]))
	for i, h := range records[0] {
		headers[i] = normaliseHeader(h)
	}

	rows := []ParsedRow{}
	for i, rec := range records[1:] {
		row := buildRow(headers, rec, i+2) // +2: 1-based, and row 1 is the header
		if isBlank(row.Values) {
			continue
		}
		rows = append(rows, row)
		if len(rows) > MaxRows {
			return nil, ErrTooManyRows
		}
	}
	if len(rows) == 0 {
		return nil, ErrEmptyFile
	}
	return rows, nil
}
