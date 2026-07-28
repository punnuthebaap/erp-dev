package imports

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
)

// 10 MB covers a 5,000-row xlsx with room to spare, and stops an upload from
// consuming the process's memory.
const maxUploadBytes = 10 << 20

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

func (h *Handler) Routes(g *gin.RouterGroup) {
	read := middleware.RequirePermission("import.read")
	exec := middleware.RequirePermission("import.execute")

	g.GET("/imports", read, h.ListJobs)
	// Before /imports/:id so "templates" is not parsed as a job id.
	g.GET("/imports/templates/:entity", read, h.Template)
	g.GET("/imports/:id", read, h.GetJob)
	g.GET("/imports/:id/rows", read, h.ListRows)
	g.GET("/imports/:id/errors.csv", read, h.ErrorCSV)
	g.POST("/imports", exec, h.Upload)
	g.POST("/imports/:id/commit", exec, h.Commit)
}

func (h *Handler) Upload(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadBytes)

	fileHeader, err := c.FormFile("file")
	if err != nil {
		httpx.Fail(c, httpx.Invalid("A file is required (multipart field 'file')", nil))
		return
	}
	entity := c.PostForm("entity")
	if entity == "" {
		httpx.Fail(c, httpx.Invalid("entity is required", map[string]string{"entity": "required"}))
		return
	}

	f, err := fileHeader.Open()
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Could not read the uploaded file", nil))
		return
	}
	defer f.Close()

	var branchOverride *uuid.UUID
	if raw := c.PostForm("branch_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Fail(c, httpx.Invalid("Invalid branch_id", nil))
			return
		}
		branchOverride = &id
	}

	out, err := h.svc.Upload(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		entity, fileHeader.Filename, c.PostForm("on_error"), f, branchOverride)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) Commit(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.Commit(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) GetJob(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.GetJob(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) ListJobs(c *gin.Context) {
	out, err := h.svc.ListJobs(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) ListRows(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	out, err := h.svc.ListRows(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		id, c.Query("status"), limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ErrorCSV returns the failed rows as the user's original columns plus _row and
// _errors, so they can fix the cells in place and re-upload.
//
// Generated on demand from staging rather than written to object storage at
// import time: it cannot go stale, and it removes a storage dependency from the
// whole feature.
func (h *Handler) ErrorCSV(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	rows, err := h.svc.ListRows(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, "invalid", 500)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	// Union of every column seen, so a row missing a column does not shift the
	// others out of alignment.
	colSet := map[string]bool{}
	for _, r := range rows {
		for k := range r.Raw {
			colSet[k] = true
		}
	}
	cols := make([]string, 0, len(colSet))
	for k := range colSet {
		cols = append(cols, k)
	}
	sort.Strings(cols)

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="import-errors-%s.csv"`, id.String()[:8]))
	c.Status(http.StatusOK)

	w := csv.NewWriter(c.Writer)
	defer w.Flush()
	_ = w.Write(append(append([]string{"_row"}, cols...), "_errors"))

	for _, r := range rows {
		rec := make([]string, 0, len(cols)+2)
		rec = append(rec, strconv.Itoa(r.RowNumber))
		for _, col := range cols {
			rec = append(rec, sanitiseCell(r.Raw[col]))
		}
		msgs := make([]string, 0, len(r.Errors))
		for _, e := range r.Errors {
			msgs = append(msgs, e.Column+": "+e.Message)
		}
		rec = append(rec, strings.Join(msgs, "; "))
		_ = w.Write(rec)
	}
}

// Template returns an empty file with the right headers plus one example row.
// Schools follow an example far more reliably than a written spec.
func (h *Handler) Template(c *gin.Context) {
	entity := c.Param("entity")
	importer, ok := h.svc.Registry().Get(entity)
	if !ok {
		httpx.Fail(c, httpx.Invalid("Unknown import type: "+entity, nil))
		return
	}

	cols := importer.Columns()
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-template.csv"`, entity))
	c.Status(http.StatusOK)

	w := csv.NewWriter(c.Writer)
	defer w.Flush()

	header := make([]string, len(cols))
	example := make([]string, len(cols))
	for i, col := range cols {
		header[i] = col.Name
		if col.Required {
			header[i] += "*"
		}
		example[i] = sanitiseCell(col.Example)
	}
	_ = w.Write(header)
	_ = w.Write(example)
}

// sanitiseCell defuses CSV injection. A cell beginning =, +, - or @ is executed
// as a formula when the file is reopened in Excel, so imported data echoed back
// into a download is a live attack path against the school's own staff.
func sanitiseCell(v string) string {
	if v == "" {
		return v
	}
	switch v[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + v
	}
	return v
}

func pathUUID(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid "+name, nil))
		return uuid.Nil, false
	}
	return id, true
}
