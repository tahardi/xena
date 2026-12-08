package agent

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	schemaName     = `[A-Za-z_][A-Za-z0-9_]{0,62}`
	schemaArg      = `(?:` + schemaName + `|content(?:_rowid)?='` + schemaName + `')`
	schemaRowCap   = 4096
	schemaCaptures = 4
)

var (
	schemaRefusal = regexp.MustCompile(`^Parse error near line ([0-9]+): table sqlite_master may not be modified$`)
	schemaInsert  = regexp.MustCompile(
		`^INSERT INTO sqlite_(?:schema|master)\(type,name,tbl_name,rootpage,sql\)VALUES\('table','(` +
			schemaName + `)','(` + schemaName + `)',0,'(?s:(.*))'\);$`,
	)
	schemaCreate = regexp.MustCompile(
		`^CREATE VIRTUAL TABLE (` + schemaName + `) USING fts5\(\s*` + schemaArg + `(?:\s*,\s*` + schemaArg + `)*\s*\)$`,
	)
	schemaContent = regexp.MustCompile(`[(,]\s*content='` + schemaName + `'`)
	shadowTables  = []string{"data", "idx", "content", "docsize", "config"}
)

func schemaErrorLines(stderr string) ([]int, error) {
	var lines []int

	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}

		m := schemaRefusal.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("checking load errors: %w", ErrUnsafeSchema)
		}

		n, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, fmt.Errorf("checking load errors: %w", ErrUnsafeSchema)
		}

		lines = append(lines, n)
	}

	if len(lines) == 0 {
		return nil, fmt.Errorf("checking load errors: %w", ErrUnsafeSchema)
	}

	return lines, nil
}

func ftsRepairScript(sqlPath string, lines []int) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}

	creates, err := readSchemaRows(sqlPath, lines)
	if err != nil {
		return "", err
	}

	var script strings.Builder

	for _, line := range lines {
		create, ok := creates[line]
		if !ok {
			return "", fmt.Errorf("checking schema row at line %d: %w", line, ErrUnsafeSchema)
		}

		name := schemaCreate.FindStringSubmatch(create)[1]
		for _, shadow := range shadowTables {
			fmt.Fprintf(&script, "DROP TABLE IF EXISTS %s_%s;\n", name, shadow)
		}

		fmt.Fprintf(&script, "%s;\nINSERT INTO %s(%s) VALUES('rebuild');\n", create, name, name)
	}

	return script.String(), nil
}

func readSchemaRows(sqlPath string, lines []int) (map[int]string, error) {
	f, err := os.Open(sqlPath)
	if err != nil {
		return nil, fmt.Errorf("opening claude-mem export: %w", err)
	}
	defer f.Close()

	r := bufio.NewReader(f)
	last := slices.Max(lines)
	creates := map[int]string{}

	for n := 1; n <= last; n++ {
		text, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("reading claude-mem export: %w", err)
		}

		if slices.Contains(lines, n) {
			start := n

			create, read, err := readSchemaRow(r, text)
			if err != nil {
				return nil, fmt.Errorf("checking schema row at line %d: %w", start, err)
			}

			creates[start] = create
			n += read
		}

		if errors.Is(err, io.EOF) {
			break
		}
	}

	return creates, nil
}

func readSchemaRow(r *bufio.Reader, first string) (string, int, error) {
	row := first
	read := 0

	for len(row) <= schemaRowCap {
		if create, ok := allowedCreate(strings.TrimSuffix(row, "\n")); ok {
			return create, read, nil
		}

		if !strings.HasSuffix(row, "\n") {
			return "", read, ErrUnsafeSchema
		}

		next, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", read, fmt.Errorf("reading claude-mem export: %w", err)
		}

		if next == "" {
			return "", read, ErrUnsafeSchema
		}

		row += next
		read++
	}

	return "", read, ErrUnsafeSchema
}

func allowedCreate(row string) (string, bool) {
	m := schemaInsert.FindStringSubmatch(row)
	if len(m) != schemaCaptures {
		return "", false
	}

	create := strings.ReplaceAll(m[3], "''", "'")

	c := schemaCreate.FindStringSubmatch(create)
	if c == nil || c[1] != m[1] || c[1] != m[2] || !schemaContent.MatchString(create) {
		return "", false
	}

	return create, true
}
