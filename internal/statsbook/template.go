package statsbook

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xuri/excelize/v2"
)

const (
	templateFilename      = "statsbook-blank.xlsx"
	maxTemplateBytes      = 4 << 20
	maxTemplateUnzipBytes = 16 << 20
	maxTemplateZipEntries = 512
)

var (
	ErrNoTemplate            = errors.New("blank WFTDA StatsBook template is missing; set STATSBOOK_TEMPLATE or place statsbook-blank.xlsx beside the executable")
	ErrUnsupportedTemplate   = errors.New("unsupported WFTDA StatsBook layout")
	ErrTemplateNotBlank      = errors.New("StatsBook must be a blank WFTDA workbook")
	ErrTemplateActiveContent = errors.New("StatsBook template must not contain macros or embedded active content")
)

func LoadTemplate() ([]byte, error) {
	if path := os.Getenv("STATSBOOK_TEMPLATE"); path != "" {
		return ReadTemplate(path)
	}
	var paths []string
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), templateFilename))
	}
	paths = append(paths, templateFilename, filepath.Join("internal", "statsbook", "templates", templateFilename))
	for _, path := range paths {
		template, err := ReadTemplate(path)
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return template, err
		}
	}
	return nil, ErrNoTemplate
}

func ReadTemplate(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxTemplateBytes+1))
	if err != nil {
		return nil, err
	}
	if err := ValidateTemplate(data); err != nil {
		return nil, err
	}
	return data, nil
}

var layoutHeaderRows = map[string][]int{
	sheetIGRF:       {3, 5, 7, 10, 11, 12, 13, 59, 60},
	sheetScore:      {2, 3, 42, 44, 45, 84},
	sheetLineups:    {2, 3, 44, 45},
	sheetPenalties:  {2, 3},
	sheetPenaltyBox: {2, 3},
}

type templateFingerprint struct {
	layout string
	sheets map[string]string
}

func ValidateTemplate(data []byte) error {
	fingerprint, err := fingerprintTemplate(data)
	if err != nil {
		return err
	}
	if fingerprint.layout != wftdaLayout {
		return ErrUnsupportedTemplate
	}
	if len(fingerprint.sheets) != len(wftdaBlankSheets) {
		return fmt.Errorf("%w: unexpected worksheet list", ErrTemplateNotBlank)
	}
	var changedSheets []string
	for sheet, digest := range fingerprint.sheets {
		if !slices.Contains(wftdaBlankSheets[sheet], digest) {
			changedSheets = append(changedSheets, sheet)
		}
	}
	if len(changedSheets) > 0 {
		slices.Sort(changedSheets)
		return fmt.Errorf("%w: unexpected worksheet contents: %s", ErrTemplateNotBlank, strings.Join(changedSheets, ", "))
	}
	return nil
}

func fingerprintTemplate(data []byte) (templateFingerprint, error) {
	if len(data) > maxTemplateBytes {
		return templateFingerprint{}, fmt.Errorf("%w: workbook exceeds %d MiB", ErrUnsupportedTemplate, maxTemplateBytes>>20)
	}
	if err := validateTemplateArchive(data); err != nil {
		return templateFingerprint{}, err
	}
	// Bound per-worksheet XML expansion before DOM allocation on the 256 MB Lambda.
	book, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{
		UnzipSizeLimit:    maxTemplateUnzipBytes,
		UnzipXMLSizeLimit: maxTemplateUnzipBytes,
	})
	if err != nil {
		return templateFingerprint{}, fmt.Errorf("%w: cannot open XLSX: %v", ErrUnsupportedTemplate, err)
	}
	defer book.Close()
	sheets := book.GetSheetList()
	if len(sheets) > 32 {
		return templateFingerprint{}, fmt.Errorf("%w: too many worksheets", ErrUnsupportedTemplate)
	}
	for req := range layoutHeaderRows {
		if !slices.Contains(sheets, req) {
			return templateFingerprint{}, fmt.Errorf("%w: missing required worksheet %q", ErrUnsupportedTemplate, req)
		}
	}
	slices.Sort(sheets)
	layout := sha256.New()
	contents := make(map[string]string, len(sheets))
	for _, sheet := range sheets {
		var sheetLayout io.Writer
		if _, tracked := layoutHeaderRows[sheet]; tracked {
			fmt.Fprintf(layout, "%q\n", sheet)
			sheetLayout = layout
		}
		digest, err := fingerprintSheet(book, sheet, sheetLayout)
		if err != nil {
			return templateFingerprint{}, fmt.Errorf("%w: worksheet %q: %v", ErrUnsupportedTemplate, sheet, err)
		}
		contents[sheet] = digest
	}
	return templateFingerprint{layout: fmt.Sprintf("%x", layout.Sum(nil)), sheets: contents}, nil
}

func fingerprintSheet(book *excelize.File, sheet string, layout io.Writer) (string, error) {
	rows, err := book.Rows(sheet)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	content := sha256.New()
	for row := 1; rows.Next(); row++ {
		values, err := rows.Columns(excelize.Options{RawCellValue: true})
		if err != nil {
			return "", err
		}
		if row > 4096 || len(values) > 256 {
			return "", errors.New("sheet exceeds the supported template dimensions")
		}
		if err := fingerprintRow(book, sheet, row, values, content, layout); err != nil {
			return "", err
		}
	}
	if err := rows.Error(); err != nil {
		return "", err
	}
	comments, err := book.GetComments(sheet)
	if err != nil {
		return "", err
	}
	slices.SortFunc(comments, func(a, b excelize.Comment) int { return strings.Compare(a.Cell, b.Cell) })
	for _, comment := range comments {
		text := comment.Text
		for _, run := range comment.Paragraph {
			text += run.Text
		}
		fmt.Fprintf(content, "%s comment %q %q\n", comment.Cell, comment.Author, text)
	}
	return fmt.Sprintf("%x", content.Sum(nil)), nil
}

func fingerprintRow(book *excelize.File, sheet string, row int, values []string, content, layout io.Writer) error {
	header := slices.Contains(layoutHeaderRows[sheet], row)
	for col, value := range values {
		cell, err := excelize.CoordinatesToCellName(col+1, row)
		if err != nil {
			return err
		}
		formula, err := book.GetCellFormula(sheet, cell)
		if err != nil {
			return err
		}
		switch {
		case formula != "":
			fmt.Fprintf(content, "%s formula %q\n", cell, formula)
			if layout != nil {
				fmt.Fprintf(layout, "%s formula %q\n", cell, formula)
			}
		case value != "":
			fmt.Fprintf(content, "%s value %q\n", cell, value)
			if header {
				fmt.Fprintf(layout, "%s header %q\n", cell, strings.Join(strings.Fields(value), " "))
			}
		}
	}
	return nil
}

func validateTemplateArchive(data []byte) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("%w: invalid XLSX archive: %v", ErrUnsupportedTemplate, err)
	}
	if len(zr.File) == 0 || len(zr.File) > maxTemplateZipEntries {
		return fmt.Errorf("%w: unexpected archive entry count", ErrUnsupportedTemplate)
	}
	seen := make(map[string]struct{}, len(zr.File))
	var declaredBytes uint64
	var readBytes int64
	hasContentTypes := false
	for _, f := range zr.File {
		isCT, err := validateArchiveEntry(f, seen, &declaredBytes, &readBytes)
		if err != nil {
			return err
		}
		if isCT {
			hasContentTypes = true
		}
	}
	if !hasContentTypes {
		return fmt.Errorf("%w: missing [Content_Types].xml", ErrUnsupportedTemplate)
	}
	return nil
}

func validateArchiveEntry(f *zip.File, seen map[string]struct{}, declaredBytes *uint64, readBytes *int64) (bool, error) {
	if err := validateArchiveEntryPath(f.Name); err != nil {
		return false, err
	}
	lower := strings.ToLower(f.Name)
	if _, dup := seen[lower]; dup {
		return false, fmt.Errorf("%w: duplicate archive entry %q", ErrUnsupportedTemplate, f.Name)
	}
	seen[lower] = struct{}{}
	if f.UncompressedSize64 > maxTemplateUnzipBytes || *declaredBytes > maxTemplateUnzipBytes-f.UncompressedSize64 {
		return false, fmt.Errorf("%w: workbook exceeds uncompressed size limit", ErrUnsupportedTemplate)
	}
	*declaredBytes += f.UncompressedSize64
	if hasForbiddenArchiveEntry(lower) {
		return false, fmt.Errorf("%w: disallowed archive entry %q", ErrTemplateActiveContent, f.Name)
	}
	return validateArchiveEntryContent(f, lower, readBytes)
}

func validateArchiveEntryPath(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return fmt.Errorf("%w: invalid archive entry %q", ErrUnsupportedTemplate, name)
	}
	for seg := range strings.SplitSeq(name, "/") {
		if seg == ".." {
			return fmt.Errorf("%w: invalid archive entry %q", ErrUnsupportedTemplate, name)
		}
	}
	return nil
}

func validateArchiveEntryContent(f *zip.File, lower string, readBytes *int64) (bool, error) {
	var validator func([]byte) error
	isContentTypes := false
	switch {
	case lower == "[content_types].xml":
		isContentTypes = true
		validator = validateContentTypes
	case strings.HasSuffix(lower, ".rels"):
		validator = func(raw []byte) error { return validateRelationships(f.Name, raw) }
	case strings.HasSuffix(lower, ".vml"):
		validator = func(raw []byte) error { return validateVML(f.Name, raw) }
	case lower == "xl/workbook.xml":
		validator = validateWorkbookXML
	default:
		return false, nil
	}
	raw, err := readBoundedZipEntry(f, readBytes)
	if err != nil {
		return false, err
	}
	return isContentTypes, validator(raw)
}

func readBoundedZipEntry(f *zip.File, totalRead *int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read archive entry %q: %v", ErrUnsupportedTemplate, f.Name, err)
	}
	defer rc.Close()
	remaining := int64(maxTemplateUnzipBytes) - *totalRead
	if remaining < 0 {
		return nil, fmt.Errorf("%w: workbook exceeds uncompressed size limit", ErrUnsupportedTemplate)
	}
	raw, err := io.ReadAll(io.LimitReader(rc, remaining+1))
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read archive entry %q: %v", ErrUnsupportedTemplate, f.Name, err)
	}
	if int64(len(raw)) > remaining {
		return nil, fmt.Errorf("%w: workbook exceeds uncompressed size limit", ErrUnsupportedTemplate)
	}
	*totalRead += int64(len(raw))
	return raw, nil
}

func hasForbiddenArchiveEntry(lower string) bool {
	for _, token := range []string{
		"vba", "macrosheet", "dialogsheet", "activex", "embeddings/",
		"externallinks/", "ctrlprops/", "webextensions/", "querytables/", "connections.xml",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	if strings.HasSuffix(lower, ".bin") && !strings.HasPrefix(lower, "xl/printersettings/") {
		return true
	}
	for _, ext := range []string{".exe", ".dll", ".bat", ".cmd", ".ps1", ".vbs", ".js", ".wsf", ".hta", ".scr", ".msi", ".sh"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func validateContentTypes(raw []byte) error {
	var ct struct {
		Defaults []struct {
			ContentType string `xml:"ContentType,attr"`
		} `xml:"Default"`
		Overrides []struct {
			ContentType string `xml:"ContentType,attr"`
		} `xml:"Override"`
	}
	if err := xml.Unmarshal(raw, &ct); err != nil {
		return fmt.Errorf("%w: invalid [Content_Types].xml: %v", ErrUnsupportedTemplate, err)
	}
	check := func(contentType string) error {
		lower := strings.ToLower(contentType)
		for _, token := range []string{
			"macroenabled", "vbaproject", "vbadata", "macrosheet", "dialogsheet",
			"activex", "oleobject", "olepackage", "officedocument.ole",
			"externallink", "webextension", "connections", "querytable", "controlproperties",
		} {
			if strings.Contains(lower, token) {
				return fmt.Errorf("%w: disallowed content type %q", ErrTemplateActiveContent, contentType)
			}
		}
		return nil
	}
	for _, d := range ct.Defaults {
		if err := check(d.ContentType); err != nil {
			return err
		}
	}
	for _, o := range ct.Overrides {
		if err := check(o.ContentType); err != nil {
			return err
		}
	}
	return nil
}

func validateRelationships(name string, raw []byte) error {
	var rels struct {
		Items []struct {
			Type       string `xml:"Type,attr"`
			Target     string `xml:"Target,attr"`
			TargetMode string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.Unmarshal(raw, &rels); err != nil {
		return fmt.Errorf("%w: invalid relationships %q: %v", ErrUnsupportedTemplate, name, err)
	}
	for _, rel := range rels.Items {
		if err := validateRelationship(rel.Type, rel.Target, rel.TargetMode); err != nil {
			return err
		}
	}
	return nil
}

func validateRelationship(relType, target, targetMode string) error {
	const hyperlinkType = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink"
	lowerType := strings.ToLower(relType)
	for _, suffix := range []string{"/package", "/control", "/ctrlprop", "/oleobject", "/attachedtemplate"} {
		if strings.HasSuffix(lowerType, suffix) {
			return fmt.Errorf("%w: disallowed relationship %q", ErrTemplateActiveContent, relType)
		}
	}
	for _, token := range []string{
		"vbaproject", "activex", "externallink", "webextension",
		"connections", "querytable", "macrosheet", "dialogsheet",
	} {
		if strings.Contains(lowerType, token) {
			return fmt.Errorf("%w: disallowed relationship %q", ErrTemplateActiveContent, relType)
		}
	}
	if strings.EqualFold(targetMode, "External") {
		lowerTarget := strings.ToLower(strings.TrimSpace(target))
		if relType != hyperlinkType || (!strings.HasPrefix(lowerTarget, "https://") && !strings.HasPrefix(lowerTarget, "http://")) {
			return fmt.Errorf("%w: disallowed external relationship %q", ErrTemplateActiveContent, target)
		}
	}
	return nil
}

func validateVML(name string, raw []byte) error {
	lower := strings.ToLower(string(raw))
	for _, token := range []string{"fmlamacro", "oleobject", "<script", "javascript:", "vbscript:"} {
		if strings.Contains(lower, token) {
			return fmt.Errorf("%w: disallowed VML active content in %q", ErrTemplateActiveContent, name)
		}
	}
	return nil
}

func validateWorkbookXML(raw []byte) error {
	var wb struct {
		ExternalReferences []struct {
			ID string `xml:"id,attr"`
		} `xml:"externalReferences>externalReference"`
		DefinedNames []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:",chardata"`
		} `xml:"definedNames>definedName"`
	}
	if err := xml.Unmarshal(raw, &wb); err != nil {
		return fmt.Errorf("%w: invalid workbook.xml: %v", ErrUnsupportedTemplate, err)
	}
	if len(wb.ExternalReferences) > 0 {
		return fmt.Errorf("%w: workbook contains external references", ErrTemplateActiveContent)
	}
	for _, dn := range wb.DefinedNames {
		lowerName := strings.ToLower(strings.TrimSpace(dn.Name))
		if lowerName != "_xlnm.print_area" && lowerName != "_xlnm.print_titles" {
			return fmt.Errorf("%w: disallowed defined name %q", ErrTemplateActiveContent, dn.Name)
		}
		if strings.Contains(dn.Value, "|") {
			return fmt.Errorf("%w: disallowed defined name formula %q", ErrTemplateActiveContent, dn.Name)
		}
	}
	return nil
}
