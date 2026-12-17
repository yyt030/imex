package sqlfuzz

import (
	"strings"
	"testing"
)

const sampleMapper = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE mapper PUBLIC "-//mybatis.org//DTD Mapper 3.0//EN" "http://mybatis.org/dtd/mybatis-3-mapper.dtd">
<mapper namespace="com.example.UserMapper">
  <sql id="Base_Column_List">id, name, age</sql>
  <select id="selectUsers" resultType="User">
    SELECT <include refid="Base_Column_List"/> FROM users
    <where>
      <if test="name != null">AND name = #{name}</if>
      <if test="age != null">AND age &gt; #{age,jdbcType=INTEGER}</if>
    </where>
    <choose>
      <when test="orderBy == 'age'">ORDER BY ${orderBy}</when>
      <otherwise>ORDER BY id</otherwise>
    </choose>
  </select>
  <select id="selectById">
    SELECT * FROM users WHERE id IN
    <foreach collection="ids" item="id" open="(" close=")" separator=",">#{id}</foreach>
  </select>
  <insert id="ignored">INSERT INTO users VALUES (#{id})</insert>
</mapper>`

func TestParseMapperSelectsOnly(t *testing.T) {
	m, err := ParseMapper([]byte(sampleMapper))
	if err != nil {
		t.Fatalf("ParseMapper: %v", err)
	}
	if m.Namespace != "com.example.UserMapper" {
		t.Fatalf("namespace = %q", m.Namespace)
	}
	if len(m.Selects) != 2 {
		t.Fatalf("selects = %d, want 2", len(m.Selects))
	}
	if m.Selects[0].ID != "selectUsers" || m.Selects[1].ID != "selectById" {
		t.Fatalf("select ids = %q, %q", m.Selects[0].ID, m.Selects[1].ID)
	}
	if len(m.Refs) != 1 || m.Refs["Base_Column_List"] == nil {
		t.Fatalf("sql fragment not parsed: %#v", m.Refs)
	}
}

func TestParseMapperDynamicNodes(t *testing.T) {
	m, _ := ParseMapper([]byte(sampleMapper))
	root := m.Selects[0].Root
	counts := map[string]int{}
	var walk func(*Node)
	walk = func(n *Node) {
		counts[n.Kind]++
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	for _, kind := range []string{"include", "if", "where", "choose", "when", "otherwise", "placeholder", "substitution"} {
		if counts[kind] == 0 {
			t.Errorf("no %q node found; kinds=%v", kind, counts)
		}
	}
}

func TestSplitTextPlaceholders(t *testing.T) {
	nodes := splitText("AND age > #{age,jdbcType=INTEGER} AND name = ${col}")
	var kinds []string
	for _, n := range nodes {
		kinds = append(kinds, n.Kind)
	}
	want := []string{"text", "placeholder", "text", "substitution"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	if nodes[1].Text != "age,jdbcType=INTEGER" {
		t.Fatalf("placeholder expr = %q", nodes[1].Text)
	}
}
