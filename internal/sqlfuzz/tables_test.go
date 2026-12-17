package sqlfuzz

import (
	"reflect"
	"testing"
)

func TestExtractSampleTables(t *testing.T) {
	mapperXML := `<?xml version="1.0" encoding="UTF-8"?>
<mapper namespace="t">
  <sql id="cols">id, name</sql>
  <select id="s1">
    SELECT <include refid="cols"/> FROM users u
    JOIN orders o ON u.id = o.uid
    -- FROM commented_out
    WHERE u.age &gt;= #{age} ORDER BY ${orderBy}
  </select>
  <select id="s2">
    SELECT * FROM (SELECT id FROM archived) t
    /* FROM block_commented */
    WHERE id IN <foreach item="i" open="(" separator="," close=")">#{i}</foreach>
  </select>
  <select id="s3">SELECT * FROM "mydb"."billing" WHERE x = ${tableName}</select>
</mapper>`
	m, err := ParseMapper([]byte(mapperXML))
	if err != nil {
		t.Fatalf("ParseMapper: %v", err)
	}
	got := ExtractSampleTables(m)
	want := []string{"users", "orders", "archived", "billing"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractSampleTables = %v, want %v", got, want)
	}
}

func TestExtractSampleTablesNoStaticTable(t *testing.T) {
	// Dynamic table name only: split into a substitution node, nothing to infer.
	m, err := ParseMapper([]byte(`<mapper namespace="t"><select id="s">SELECT * FROM ${tbl} WHERE 1=1</select></mapper>`))
	if err != nil {
		t.Fatalf("ParseMapper: %v", err)
	}
	if got := ExtractSampleTables(m); len(got) != 0 {
		t.Fatalf("want no tables, got %v", got)
	}
}

func TestCleanTableToken(t *testing.T) {
	cases := []struct{ in, want string }{
		{"users", "users"},
		{"`users`", "users"},
		{`"users"`, "users"},
		{"[users]", "users"},
		{"`mydb`.`users`", "users"},
		{"schema.users", "users"},
		{"users,", "users"},
		{"DUAL", ""},
		{"'literal'", ""},
		{"(SELECT", ""},
	}
	for _, c := range cases {
		if got := cleanTableToken(c.in); got != c.want {
			t.Errorf("cleanTableToken(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
