package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const ftsDump = `PRAGMA foreign_keys=OFF;
BEGIN TRANSACTION;
CREATE TABLE observations(id INTEGER PRIMARY KEY, title TEXT, text TEXT);
INSERT INTO observations VALUES(1,'alpha','bravo charlie');
INSERT INTO observations VALUES(2,'delta','echo');
PRAGMA writable_schema=ON;
INSERT INTO sqlite_schema(type,name,tbl_name,rootpage,sql)VALUES('table','observations_fts','observations_fts',0,'CREATE VIRTUAL TABLE observations_fts USING fts5(
  title,
  text,
  content=''observations'',
  content_rowid=''id''
)');
CREATE TABLE IF NOT EXISTS 'observations_fts_data'(id INTEGER PRIMARY KEY, block BLOB);
INSERT INTO observations_fts_data VALUES(1,X'020203');
INSERT INTO observations_fts_data VALUES(10,X'000000000101010001010101');
CREATE TABLE IF NOT EXISTS 'observations_fts_idx'(segid, term, pgno, PRIMARY KEY(segid, term)) WITHOUT ROWID;
INSERT INTO observations_fts_idx VALUES(1,X'',2);
CREATE TABLE IF NOT EXISTS 'observations_fts_docsize'(id INTEGER PRIMARY KEY, sz BLOB);
INSERT INTO observations_fts_docsize VALUES(1,X'0102');
INSERT INTO observations_fts_docsize VALUES(2,X'0101');
CREATE TABLE IF NOT EXISTS 'observations_fts_config'(k PRIMARY KEY, v) WITHOUT ROWID;
INSERT INTO observations_fts_config VALUES('version',4);
PRAGMA writable_schema=OFF;
COMMIT;
`

const observationsRow = `INSERT INTO sqlite_schema(type,name,tbl_name,rootpage,sql)VALUES(` +
	`'table','observations_fts','observations_fts',0,'CREATE VIRTUAL TABLE observations_fts USING fts5(
  title,
  subtitle,
  narrative,
  text,
  facts,
  concepts,
  content=''observations'',
  content_rowid=''id''
)');
`

const observationsScript = `DROP TABLE IF EXISTS observations_fts_data;
DROP TABLE IF EXISTS observations_fts_idx;
DROP TABLE IF EXISTS observations_fts_content;
DROP TABLE IF EXISTS observations_fts_docsize;
DROP TABLE IF EXISTS observations_fts_config;
CREATE VIRTUAL TABLE observations_fts USING fts5(
  title,
  subtitle,
  narrative,
  text,
  facts,
  concepts,
  content='observations',
  content_rowid='id'
);
INSERT INTO observations_fts(observations_fts) VALUES('rebuild');
`

const summariesRow = `INSERT INTO sqlite_schema(type,name,tbl_name,rootpage,sql)VALUES(` +
	`'table','session_summaries_fts','session_summaries_fts',0,` +
	`'CREATE VIRTUAL TABLE session_summaries_fts USING fts5(request, content=''session_summaries'', ` +
	`content_rowid=''id'')');
`

const summariesScript = `DROP TABLE IF EXISTS session_summaries_fts_data;
DROP TABLE IF EXISTS session_summaries_fts_idx;
DROP TABLE IF EXISTS session_summaries_fts_content;
DROP TABLE IF EXISTS session_summaries_fts_docsize;
DROP TABLE IF EXISTS session_summaries_fts_config;
CREATE VIRTUAL TABLE session_summaries_fts USING fts5(request, content='session_summaries', content_rowid='id');
INSERT INTO session_summaries_fts(session_summaries_fts) VALUES('rebuild');
`

func schemaRow(name, sql string) string {
	return `INSERT INTO sqlite_schema(type,name,tbl_name,rootpage,sql)VALUES('table','` +
		name + `','` + name + `',0,'` + sql + `');` + "\n"
}

func TestSchemaErrorLines(t *testing.T) {
	refusal := "Parse error near line %s: table sqlite_master may not be modified\n"

	tests := []struct {
		name    string
		stderr  string
		want    []int
		wantErr error
	}{
		{
			name:   "happy path - one refusal",
			stderr: strings.ReplaceAll(refusal, "%s", "8"),
			want:   []int{8},
		},
		{
			name:   "happy path - two refusals",
			stderr: strings.ReplaceAll(refusal, "%s", "34142") + strings.ReplaceAll(refusal, "%s", "70804"),
			want:   []int{34142, 70804},
		},
		{
			name:   "happy path - trailing blank line ignored",
			stderr: strings.ReplaceAll(refusal, "%s", "8") + "\n",
			want:   []int{8},
		},
		{
			name:    "error - empty stderr",
			stderr:  "",
			wantErr: ErrUnsafeSchema,
		},
		{
			name:    "error - dot-command line",
			stderr:  "line 1: cannot run .shell in safe mode\n",
			wantErr: ErrUnsafeSchema,
		},
		{
			name:    "error - refusal mixed with another line",
			stderr:  strings.ReplaceAll(refusal, "%s", "8") + "Runtime error near line 9: no such table: x\n",
			wantErr: ErrUnsafeSchema,
		},
		{
			name:    "error - line number is not a number",
			stderr:  strings.ReplaceAll(refusal, "%s", "eight"),
			wantErr: ErrUnsafeSchema,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			stderr := tt.stderr

			// when
			got, err := schemaErrorLines(stderr)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestFtsRepairScript(t *testing.T) {
	filler := "SELECT 1;\n"
	contentRowid := "content=''observations'', content_rowid=''id''"

	tests := []struct {
		name    string
		dump    string
		lines   []int
		want    string
		wantErr error
	}{
		{
			name:  "happy path - real observations row over ten lines",
			dump:  strings.Repeat(filler, 4) + observationsRow + filler,
			lines: []int{5},
			want:  observationsScript,
		},
		{
			name:  "happy path - two rows in the order given",
			dump:  filler + observationsRow + filler + summariesRow,
			lines: []int{2, 13},
			want:  observationsScript + summariesScript,
		},
		{
			name:  "happy path - two rows given in reverse file order",
			dump:  filler + observationsRow + filler + summariesRow,
			lines: []int{13, 2},
			want:  summariesScript + observationsScript,
		},
		{
			name:  "happy path - no line numbers",
			dump:  observationsRow,
			lines: nil,
			want:  "",
		},
		{
			name:    "error - fts4 module",
			dump:    filler + schemaRow("x_fts", "CREATE VIRTUAL TABLE x_fts USING fts4(a, "+contentRowid+")"),
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name: "error - tokenize argument",
			dump: filler + schemaRow(
				"x_fts",
				"CREATE VIRTUAL TABLE x_fts USING fts5(a, tokenize=''unicode61'', "+contentRowid+")",
			),
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name:    "error - contentless table",
			dump:    filler + schemaRow("x_fts", "CREATE VIRTUAL TABLE x_fts USING fts5(a, content='''')"),
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name:    "error - no content argument",
			dump:    filler + schemaRow("x_fts", "CREATE VIRTUAL TABLE x_fts USING fts5(a, b)"),
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name: "error - second statement smuggled in",
			dump: filler + schemaRow(
				"x_fts",
				"CREATE VIRTUAL TABLE x_fts USING fts5(a, "+contentRowid+"); ATTACH ''/etc/x'' AS e",
			),
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name: "error - view row",
			dump: filler + `INSERT INTO sqlite_schema(type,name,tbl_name,rootpage,sql)VALUES('view','x_fts','x_fts',0,` +
				`'CREATE VIRTUAL TABLE x_fts USING fts5(a, ` + contentRowid + `)');` + "\n",
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name:    "error - name and create text disagree",
			dump:    filler + schemaRow("x_fts", "CREATE VIRTUAL TABLE y_fts USING fts5(a, "+contentRowid+")"),
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name: "error - double-quoted table name",
			dump: filler + `INSERT INTO sqlite_schema(type,name,tbl_name,rootpage,sql)VALUES(` +
				`'table','"x fts"','"x fts"',0,'CREATE VIRTUAL TABLE "x fts" USING fts5(a, ` + contentRowid + `)');` +
				"\n",
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name: "error - rootpage not zero",
			dump: filler + `INSERT INTO sqlite_schema(type,name,tbl_name,rootpage,sql)VALUES('table','x_fts','x_fts',2,` +
				`'CREATE VIRTUAL TABLE x_fts USING fts5(a, ` + contentRowid + `)');` + "\n",
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name: "error - statement over the cap",
			dump: filler + schemaRow(
				"x_fts",
				"CREATE VIRTUAL TABLE x_fts USING fts5(a,"+strings.Repeat("\n  a,", 1000)+contentRowid+")",
			),
			lines:   []int{2},
			wantErr: ErrUnsafeSchema,
		},
		{
			name:    "error - line inside an earlier row",
			dump:    filler + observationsRow + filler,
			lines:   []int{2, 3},
			wantErr: ErrUnsafeSchema,
		},
		{
			name:    "error - line past the end of the file",
			dump:    observationsRow,
			lines:   []int{40},
			wantErr: ErrUnsafeSchema,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// given
			path := filepath.Join(t.TempDir(), "claude-mem.sql")
			writeFile(t, path, tt.dump)

			// when
			got, err := ftsRepairScript(path, tt.lines)

			// then
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
