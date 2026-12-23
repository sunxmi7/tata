package tata

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type adminPage struct {
	Limit  int
	Offset int
}

func parseAdminPage(r *http.Request) (adminPage, error) {
	p := adminPage{Limit: 50}
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return p, biz("分页参数不正确")
		}
		p.Limit = n
	}
	if p.Limit > 200 {
		p.Limit = 200
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return p, biz("分页参数不正确")
		}
		p.Offset = n
	}
	return p, nil
}

func writeAdminPage(w http.ResponseWriter, items any, total, limit, offset int) {
	writeOK(w, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

func parseTimeRange(r *http.Request, fromKey, toKey string) (from, to *time.Time, err error) {
	if fromKey == "" {
		fromKey = "from"
	}
	if toKey == "" {
		toKey = "to"
	}
	if raw := strings.TrimSpace(r.URL.Query().Get(fromKey)); raw != "" {
		t, perr := parseAdminTime(raw)
		if perr != nil {
			return nil, nil, biz("开始时间不正确")
		}
		from = &t
	}
	if raw := strings.TrimSpace(r.URL.Query().Get(toKey)); raw != "" {
		t, perr := parseAdminTime(raw)
		if perr != nil {
			return nil, nil, biz("结束时间不正确")
		}
		to = &t
	}
	if from != nil && to != nil && to.Before(*from) {
		return nil, nil, biz("时间范围不正确")
	}
	return from, to, nil
}

// inclusiveAdminTimeRange 与 parseTimeRange 相同。只传日期的结束日包含当天 23:59:59.999999999（上海时间）。
func inclusiveAdminTimeRange(r *http.Request) (from, to *time.Time, err error) {
	from, to, err = parseTimeRange(r, "from", "to")
	if err != nil || to == nil {
		return from, to, err
	}
	if len(strings.TrimSpace(r.URL.Query().Get("to"))) == 10 {
		end := to.Add(24*time.Hour - time.Nanosecond)
		to = &end
	}
	return from, to, nil
}

func parseAdminTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("bad time")
}

func writeTable(w http.ResponseWriter, r *http.Request, filename string, header []string, rows [][]string) error {
	if r != nil && strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("format")), "xlsx") {
		base := strings.TrimSuffix(filename, ".csv")
		return writeXLSX(w, base+".xlsx", header, rows)
	}
	return writeCSV(w, filename, header, rows)
}

func writeCSV(w http.ResponseWriter, filename string, header []string, rows [][]string) error {
	if filename == "" {
		filename = "export.csv"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	// UTF-8 BOM for Excel.
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, row := range rows {
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeXLSX(w http.ResponseWriter, filename string, header []string, rows [][]string) error {
	if filename == "" {
		filename = "export.xlsx"
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
</Types>`,
		"_rels/.rels": `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`,
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<sheets><sheet name="导出" sheetId="1" r:id="rId1"/></sheets>
</workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`,
		"xl/worksheets/sheet1.xml": sheetXML(header, rows),
	}
	order := []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"}
	for _, name := range order {
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := f.Write([]byte(files[name])); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	_, err := w.Write(buf.Bytes())
	return err
}

func sheetXML(header []string, rows [][]string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	writeXLSXRow(&b, 1, header)
	for i, row := range rows {
		writeXLSXRow(&b, i+2, row)
	}
	b.WriteString(`</sheetData></worksheet>`)
	return b.String()
}

func writeXLSXRow(b *strings.Builder, index int, cells []string) {
	b.WriteString(`<row r="`)
	b.WriteString(strconv.Itoa(index))
	b.WriteString(`">`)
	for i, cell := range cells {
		ref := xlsxCol(i) + strconv.Itoa(index)
		b.WriteString(`<c r="`)
		b.WriteString(ref)
		b.WriteString(`" t="inlineStr"><is><t>`)
		b.WriteString(xmlEscape(cell))
		b.WriteString(`</t></is></c>`)
	}
	b.WriteString(`</row>`)
}

func xlsxCol(i int) string {
	i++
	var col string
	for i > 0 {
		i--
		col = string(rune('A'+i%26)) + col
		i /= 26
	}
	return col
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func clientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	if xrip := strings.TrimSpace(r.Header.Get("X-Real-IP")); xrip != "" {
		return xrip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

func queryBoolFilter(raw string) (set bool, value bool, err error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	switch raw {
	case "":
		return false, false, nil
	case "1", "true", "yes":
		return true, true, nil
	case "0", "false", "no":
		return true, false, nil
	default:
		return false, false, biz("筛选参数不正确")
	}
}

func nullableStringPtr(v *string) any {
	if v == nil || strings.TrimSpace(*v) == "" {
		return nil
	}
	return strings.TrimSpace(*v)
}
