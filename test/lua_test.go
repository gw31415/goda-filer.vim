package test

// The checks of the Lua side by EmmyLua (emmylua_check and emmylua_doc_cli of
// https://github.com/EmmyLuaLs/emmylua-analyzer-rust), skipped when they are
// not installed:
//
//   - TestLuaAPI: the modules of lua/goda_filer and their functions (names,
//     parameters) are those of testdata/lua-api.txt. GODA_FILER_UPDATE=1
//     writes it again.
//   - TestLuaEditorBoundary: only the adapters of the editors
//     (lua/goda_filer/host/nvim.lua, host/vim.lua) and host/init.lua, which
//     picks one, name the global vim: the rest of the Lua side reaches the
//     editor through require('goda_filer.host'), with the fields
//     goda_filer.Host has and the arguments they take.
//   - TestLuaNvimAdapter: the adapter of Neovim has every field of the
//     interface goda_filer.Host (lua/goda_filer/host/meta.lua) with its type,
//     checked against the Lua API of the Neovim found on $PATH.
//   - TestLuaVimAdapter: so has the adapter of Vim, checked against the Lua
//     interface of Vim (test/emmyrc/vim/vim.lua).
//   - TestLuaHostPure: the functions of lua/goda_filer/host/lua.lua (the
//     adapter of Vim has them) give what those of Neovim give.
//   - TestLuaVimDiff: diff_indices of the adapter of Vim (diff() of Vim)
//     gives the hunks that of Neovim gives.
//   - TestLuaNvimAPI: every field of goda_filer.host.Api is, in the adapter
//     of Neovim, the API function nvim_{field} itself, whose parameters and
//     result (api_info()) are those the field declares. (EmmyLua does not
//     compare the parameters of two function types.)

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func root(t *testing.T) string {
	t.Helper()
	r, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Read every file of lua/, so that go test runs the checks again when one
// changes (it caches a result by the files the test opens itself).
func readLua(t *testing.T) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(root(t), "lua"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		_, err = os.ReadFile(p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func tool(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skip(name + " is not installed")
	}
	readLua(t)
	return p
}

type docParam struct {
	Name string `json:"name"`
}

type docMember struct {
	Type   string     `json:"type"`
	Name   string     `json:"name"`
	Params []docParam `json:"params"`
	IsMeth bool       `json:"is_meth"`
}

type docModule struct {
	Name    string      `json:"name"`
	Members []docMember `json:"members"`
}

// The modules of lua/goda_filer (but goda_filer.host and goda_filer.util)
// as lines: "module.name(params)", "module.name field".
func luaAPI(t *testing.T) string {
	doc := tool(t, "emmylua_doc_cli")
	out := filepath.Join(t.TempDir(), "api.json")
	cmd := exec.Command(doc, "-f", "json", "-o", out, filepath.Join(root(t), "lua"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("emmylua_doc_cli: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Modules []docModule `json:"modules"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, m := range d.Modules {
		// The adapter of the editor and the helpers on Lua values are not
		// interfaces of the plugin.
		if m.Name == "goda_filer.host" || strings.HasPrefix(m.Name, "goda_filer.host.") || m.Name == "goda_filer.util" {
			continue
		}
		lines = append(lines, m.Name+" module")
		for _, f := range m.Members {
			var ps []string
			for _, p := range f.Params {
				ps = append(ps, p.Name)
			}
			sep := "."
			if f.IsMeth {
				sep = ":"
			}
			if f.Type == "fn" {
				lines = append(lines, fmt.Sprintf("%s%s%s(%s)", m.Name, sep, f.Name, strings.Join(ps, ", ")))
			} else {
				lines = append(lines, fmt.Sprintf("%s%s%s %s", m.Name, sep, f.Name, f.Type))
			}
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

func TestLuaAPI(t *testing.T) {
	got := luaAPI(t)
	golden := filepath.Join("testdata", "lua-api.txt")
	if os.Getenv("GODA_FILER_UPDATE") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("the Lua API is not that of %s:\n%s", golden, lineDiff(string(want), got))
	}
}

// The lines only in a (-) and only in b (+).
func lineDiff(a, b string) string {
	in := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, l := range strings.Split(s, "\n") {
			m[l] = true
		}
		return m
	}
	ma, mb := in(a), in(b)
	var out []string
	for _, l := range strings.Split(a, "\n") {
		if !mb[l] {
			out = append(out, "- "+l)
		}
	}
	for _, l := range strings.Split(b, "\n") {
		if !ma[l] {
			out = append(out, "+ "+l)
		}
	}
	return strings.Join(out, "\n")
}

type checkDiag struct {
	Code     string `json:"code"`
	Severity int    `json:"severity"`
	Message  string `json:"message"`
	Range    struct {
		Start struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"start"`
	} `json:"range"`
}

type checkFile struct {
	File        string      `json:"file"`
	Diagnostics []checkDiag `json:"diagnostics"`
}

// emmylua_check of the workspace lua/ with config, the files of ignore left
// out: file:line: code: message, for the codes asked (none: every error and
// warning).
func emmyCheck(t *testing.T, config string, ignore []string, codes ...string) []string {
	return emmyCheckIf(t, config, ignore, nil, codes...)
}

// emmyCheck, with the diagnostics of the codes of keep taken only when keep
// says so of the text of their line before them.
func emmyCheckIf(t *testing.T, config string, ignore []string, keep map[string]func(before string) bool, codes ...string) []string {
	t.Helper()
	check := tool(t, "emmylua_check")
	out := filepath.Join(t.TempDir(), "check.json")
	args := []string{"-c", config, "-f", "json", "--output", out}
	if len(ignore) > 0 {
		args = append(args, "-i", strings.Join(ignore, ","))
	}
	args = append(args, filepath.Join(root(t), "lua"))
	cmd := exec.Command(check, args...)
	b, _ := cmd.CombinedOutput() // exits non-zero for any diagnostic
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("emmylua_check: %v\n%s", err, b)
	}
	var files []checkFile
	if err := json.Unmarshal(data, &files); err != nil {
		t.Fatalf("emmylua_check output: %v\n%s", err, data)
	}
	want := map[string]bool{}
	for _, c := range codes {
		want[c] = true
	}
	var found []string
	for _, f := range files {
		rel, _ := filepath.Rel(root(t), f.File)
		var lines []string
		if len(keep) > 0 {
			src, err := os.ReadFile(f.File)
			if err != nil {
				t.Fatal(err)
			}
			lines = strings.Split(string(src), "\n")
		}
		for _, d := range f.Diagnostics {
			if k := keep[d.Code]; k != nil {
				before := ""
				if l := d.Range.Start.Line; l < len(lines) {
					// (A column in UTF-16 units: the text before it is ASCII here.)
					before = lines[l][:min(d.Range.Start.Character, len(lines[l]))]
				}
				if !k(before) {
					continue
				}
			}
			if want[d.Code] || len(codes) == 0 && d.Severity >= 1 && d.Severity <= 2 {
				found = append(found, fmt.Sprintf("%s:%d: %s: %s", rel, d.Range.Start.Line+1, d.Code, d.Message))
			}
		}
	}
	sort.Strings(found)
	return found
}

func TestLuaEditorBoundary(t *testing.T) {
	config := filepath.Join(root(t), "test", "emmyrc", "core.json")
	// A field of the adapter or of goda_filer.util that is not there.
	member := func(before string) bool {
		return strings.HasSuffix(before, "host.") || strings.HasSuffix(before, "util.")
	}
	found := emmyCheckIf(t, config, []string{"**/host/nvim.lua", "**/host/vim.lua", "**/host/init.lua"},
		map[string]func(string) bool{"undefined-field": member},
		"undefined-global", "undefined-field", "missing-parameter", "redundant-parameter")
	if len(found) > 0 {
		t.Fatalf("outside the adapters (lua/goda_filer/host/nvim.lua, vim.lua, init.lua), the Lua side names a global it does not define (the editor is require('goda_filer.host')), or calls the adapter with what it does not take:\n%s",
			strings.Join(found, "\n"))
	}
}

func TestLuaNvimAdapter(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}
	b, err := exec.Command(nvim, "--clean", "--headless", "--cmd", "lua io.stdout:write(vim.env.VIMRUNTIME) vim.cmd.qa()").Output()
	if err != nil {
		t.Fatal(err)
	}
	runtime := strings.TrimSpace(string(b))
	tmpl, err := os.ReadFile(filepath.Join(root(t), "test", "emmyrc", "nvim.json"))
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "emmyrc.json")
	data := strings.ReplaceAll(string(tmpl), "$VIMRUNTIME", filepath.ToSlash(runtime))
	if err := os.WriteFile(config, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	// Only the adapter: the rest of the Lua side is checked without Neovim.
	found := emmyCheck(t, config, []string{"goda_filer/*.lua", "goda_filer/plugins/**", "**/host/vim.lua"})
	var mine []string
	for _, f := range found {
		if strings.HasPrefix(f, filepath.Join("lua", "goda_filer", "host")) {
			mine = append(mine, f)
		}
	}
	if len(mine) > 0 {
		t.Fatalf("the adapter of Neovim is not goda_filer.Host:\n%s", strings.Join(mine, "\n"))
	}
}

func TestLuaVimAdapter(t *testing.T) {
	tmpl, err := os.ReadFile(filepath.Join(root(t), "test", "emmyrc", "vim.json"))
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "emmyrc.json")
	data := strings.ReplaceAll(string(tmpl), "$ROOT", filepath.ToSlash(root(t)))
	if err := os.WriteFile(config, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	// The adapter of Vim and what it is made of.
	found := emmyCheck(t, config, []string{"goda_filer/*.lua", "goda_filer/plugins/**", "**/host/nvim.lua"})
	var mine []string
	for _, f := range found {
		if strings.HasPrefix(f, filepath.Join("lua", "goda_filer", "host")) {
			mine = append(mine, f)
		}
	}
	if len(mine) > 0 {
		t.Fatalf("the adapter of Vim is not goda_filer.Host:\n%s", strings.Join(mine, "\n"))
	}
}

type docType struct {
	Name    string `json:"name"`
	Members []struct {
		Name string `json:"name"`
		Typ  string `json:"typ"`
	} `json:"members"`
}

// The declared types of the fields of the class name: field -> type.
func classFields(t *testing.T, name string) map[string]string {
	t.Helper()
	doc := tool(t, "emmylua_doc_cli")
	out := filepath.Join(t.TempDir(), "doc.json")
	cmd := exec.Command(doc, "-f", "json", "-o", out, filepath.Join(root(t), "lua"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("emmylua_doc_cli: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Types []docType `json:"types"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	for _, ty := range d.Types {
		if ty.Name == name {
			fields := map[string]string{}
			for _, m := range ty.Members {
				fields[m.Name] = m.Typ
			}
			return fields
		}
	}
	t.Fatalf("no class %s", name)
	return nil
}

// The parameters and the result of a type "fun(a: T, b: U) -> R": the types
// of the parameters, and R ("" for none).
func funType(typ string) ([]string, string, bool) {
	if !strings.HasPrefix(typ, "fun(") {
		return nil, "", false
	}
	depth, end := 0, -1
	for i := 3; i < len(typ); i++ {
		switch typ[i] {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			depth--
		}
		if depth == 0 {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, "", false
	}
	var params []string
	inner := typ[4:end]
	depth, start := 0, 0
	for i := 0; i <= len(inner); i++ {
		if i < len(inner) {
			switch inner[i] {
			case '(', '{', '[':
				depth++
			case ')', '}', ']':
				depth--
			}
		}
		if i == len(inner) || inner[i] == ',' && depth == 0 {
			p := strings.TrimSpace(inner[start:i])
			if p != "" {
				if k := strings.Index(p, ":"); k >= 0 {
					p = strings.TrimSpace(p[k+1:])
				}
				params = append(params, p)
			}
			start = i + 1
		}
	}
	ret := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(typ[end+1:]), "->"))
	return params, ret, true
}

// Whether the Lua type lua (as EmmyLua writes it) is what the API type api
// (of api_info()) is in Lua.
func apiTypeIs(api, lua string) bool {
	lua = strings.TrimSuffix(lua, "?")
	switch {
	case api == "Integer" || api == "Buffer" || api == "Window" || api == "Tabpage":
		return lua == "integer"
	case api == "String":
		return lua == "string"
	case api == "Boolean":
		return lua == "boolean"
	case api == "LuaRef":
		return lua == "function" || strings.HasPrefix(lua, "fun(")
	case strings.HasPrefix(api, "ArrayOf(") || api == "Array":
		return strings.HasSuffix(lua, "[]") || strings.HasPrefix(lua, "[") || lua == "table"
	case strings.HasPrefix(api, "Dict") || api == "Dictionary":
		return strings.HasPrefix(lua, "{") || lua == "table"
	case api == "Object":
		return true
	}
	return false
}

func TestLuaNvimAPI(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}
	fields := classFields(t, "goda_filer.host.Api")
	var names []string
	for n := range fields {
		names = append(names, n)
	}
	sort.Strings(names)
	// In Neovim: is the field the API function, and what api_info() says of
	// it.
	script := filepath.Join(t.TempDir(), "api.lua")
	err = os.WriteFile(script, []byte(`
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_ROOT')))
local host = require('goda_filer.host.nvim')
local by = {}
for _, f in ipairs(vim.fn.api_info().functions) do
  by[f.name] = f
end
local out = {}
for name in vim.gsplit(assert(os.getenv('GODA_FILER_FIELDS')), ',') do
  local f = by['nvim_' .. name]
  local params = {}
  for i, p in ipairs(f and f.parameters or {}) do
    params[i] = p[1]
  end
  out[name] = {
    found = f ~= nil,
    same = host[name] ~= nil and host[name] == vim.api['nvim_' .. name],
    params = params,
    result = f and f.return_type or '',
  }
end
io.stdout:write(vim.json.encode(out))
`), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nvim, "--clean", "--headless", "-l", script)
	cmd.Env = append(os.Environ(), "GODA_FILER_ROOT="+root(t), "GODA_FILER_FIELDS="+strings.Join(names, ","))
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("nvim: %v\n%s", err, b)
	}
	var got map[string]struct {
		Found  bool     `json:"found"`
		Same   bool     `json:"same"`
		Params []string `json:"params"`
		Result string   `json:"result"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	var bad []string
	for _, n := range names {
		g := got[n]
		params, ret, ok := funType(fields[n])
		switch {
		case !g.Found:
			bad = append(bad, fmt.Sprintf("%s: no API function nvim_%s", n, n))
		case !g.Same:
			bad = append(bad, fmt.Sprintf("%s: not nvim_%s itself", n, n))
		case !ok:
			bad = append(bad, fmt.Sprintf("%s: %s is not a function type", n, fields[n]))
		case len(params) != len(g.Params):
			bad = append(bad, fmt.Sprintf("%s: %d parameters, nvim_%s has %d (%s)", n, len(params), n, len(g.Params), strings.Join(g.Params, ", ")))
		default:
			for i, p := range params {
				if !apiTypeIs(g.Params[i], p) {
					bad = append(bad, fmt.Sprintf("%s: parameter %d is %s, nvim_%s takes %s", n, i+1, p, n, g.Params[i]))
				}
			}
			if (g.Result == "void") != (ret == "") || ret != "" && !apiTypeIs(g.Result, ret) {
				bad = append(bad, fmt.Sprintf("%s: gives %q, nvim_%s gives %s", n, ret, n, g.Result))
			}
		}
	}
	if len(bad) > 0 {
		t.Fatalf("goda_filer.host.Api is not the Neovim API:\n%s", strings.Join(bad, "\n"))
	}
}

// TestLuaUtil: the functions of goda_filer.util give what the functions of
// Neovim of the same names give, on random values.
func TestLuaUtil(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}
	readLua(t)
	script := filepath.Join(t.TempDir(), "util.lua")
	err = os.WriteFile(script, []byte(`
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_ROOT')))
local util = require('goda_filer.util')
math.randomseed(1)
local chars = { ' ', '\t', '\n', 'a', 'b', '/', '.', '%', 'é' }
local function str()
  local out = {}
  for _ = 1, math.random(0, 8) do
    out[#out + 1] = chars[math.random(#chars)]
  end
  return table.concat(out)
end
local function value(depth)
  local k = math.random(depth > 2 and 4 or 6)
  if k == 1 then
    return str()
  elseif k == 2 then
    return math.random(-3, 3)
  elseif k == 3 then
    return math.random() < 0.5
  elseif k == 4 then
    return vim.NIL
  elseif k == 5 then
    local t = {}
    for i = 1, math.random(0, 4) do
      t[i] = value(depth + 1)
    end
    return t
  end
  local t = math.random() < 0.3 and vim.empty_dict() or {}
  for _ = 1, math.random(0, 4) do
    t[str()] = value(depth + 1)
  end
  return t
end
local bad = {}
local function same(name, a, b)
  if not vim.deep_equal(a, b) then
    bad[#bad + 1] = name .. ': ' .. vim.inspect(a) .. ' ~= ' .. vim.inspect(b)
  end
end
for _ = 1, 2000 do
  local s, p = str(), str()
  same('trim', util.trim(s), vim.trim(s))
  same('startswith', util.startswith(s, p), vim.startswith(s, p))
  same('startswith prefix', util.startswith(p .. s, p), vim.startswith(p .. s, p))
  same('joinpath', util.joinpath(s, p, 'x'), vim.fs.joinpath(s, p, 'x'))
  local a, b = value(0), value(0)
  same('deep_equal', util.deep_equal(a, b), vim.deep_equal(a, b))
  same('deep_equal self', util.deep_equal(a, vim.deepcopy(a)), vim.deep_equal(a, vim.deepcopy(a)))
  local c, d = util.deepcopy(a), vim.deepcopy(a)
  same('deepcopy', c, d)
  if type(a) == 'table' then
    same('deepcopy meta', getmetatable(c), getmetatable(d))
    same('deepcopy fresh', c ~= a, d ~= a)
    same('tbl_keys', #util.tbl_keys(a), #vim.tbl_keys(a))
    same('tbl_map', util.tbl_map(type, a), vim.tbl_map(type, a))
    local n = #a
    local i, j = math.random(0, n + 1), math.random(0, n + 1)
    same('list_slice', util.list_slice(a, i, j), vim.list_slice(a, i, j))
    same('list_slice all', util.list_slice(a), vim.list_slice(a))
    same('list_extend', util.list_extend({ 1 }, a, i, j), vim.list_extend({ 1 }, a, i, j))
    same('list_extend all', util.list_extend({}, a), vim.list_extend({}, a))
  end
end
io.stdout:write(#bad == 0 and 'OK' or table.concat(bad, '\n', 1, math.min(#bad, 20)))
`), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nvim, "--clean", "--headless", "-l", script)
	cmd.Env = append(os.Environ(), "GODA_FILER_ROOT="+root(t))
	b, err := cmd.CombinedOutput()
	if err != nil || string(b) != "OK" {
		t.Fatalf("goda_filer.util is not the Neovim functions: %v\n%s", err, b)
	}
}

func TestLuaHostPure(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}
	readLua(t)
	script := filepath.Join(t.TempDir(), "pure.lua")
	err = os.WriteFile(script, []byte(`
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_ROOT')))
local L = require('goda_filer.host.lua')
math.randomseed(1)
local parts = { '', '.', '..', '~', '$HOME', '$GODA_NONE', 'a', 'b.c', ' ', 'é', '/', '//' }
local bad = {}
local function same(name, x, a, b)
  if a ~= b then
    bad[#bad + 1] = name .. ' ' .. vim.inspect(x) .. ': ' .. vim.inspect(a) .. ' ~= ' .. vim.inspect(b)
  end
end
local home = assert(vim.uv.os_homedir())
for _ = 1, 3000 do
  local p = {}
  for i = 1, math.random(0, 6) do
    p[i] = parts[math.random(#parts)]
  end
  local path = (math.random() < 0.5 and '/' or '') .. table.concat(p, math.random() < 0.8 and '/' or '//')
  if path ~= '' then
    same('normalize', path, L.normalize(path, home), vim.fs.normalize(path))
  end
  local bytes = {}
  for i = 1, math.random(0, 12) do
    bytes[i] = string.char(math.random(0, 255))
  end
  local s = table.concat(bytes)
  local enc = vim.base64.encode(s)
  same('base64_encode', s, L.base64_encode(s), enc)
  same('base64_decode', enc, L.base64_decode(enc), s)
end
for _, s in ipairs({ 'not base64!', 'abc', '====' }) do
  local ok1 = pcall(L.base64_decode, s)
  local ok2 = pcall(vim.base64.decode, s)
  same('base64_decode error', s, ok1, ok2)
end
io.stdout:write(#bad == 0 and 'OK' or table.concat(bad, '\n', 1, math.min(#bad, 20)))
`), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nvim, "--clean", "--headless", "-l", script)
	cmd.Env = append(os.Environ(), "GODA_FILER_ROOT="+root(t))
	b, err := cmd.CombinedOutput()
	if err != nil || string(b) != "OK" {
		t.Fatalf("goda_filer.host.lua is not the Neovim functions: %v\n%s", err, b)
	}
}

// A Vim with +lua: $GODA_FILER_VIM, else vim on $PATH; "" when there is none.
func luaVim() string {
	vim := os.Getenv("GODA_FILER_VIM")
	if vim == "" {
		vim, _ = exec.LookPath("vim")
	}
	if vim == "" {
		return ""
	}
	if out, err := exec.Command(vim, "--version").Output(); err != nil || !strings.Contains(string(out), "+lua") {
		return ""
	}
	return vim
}

func TestLuaVimDiff(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}
	vim := luaVim()
	if vim == "" {
		t.Skip("no vim with +lua")
	}
	readLua(t)
	dir := t.TempDir()
	// The same pairs of texts in both editors: the hunks, one line each.
	script := filepath.Join(dir, "diff.lua")
	out := filepath.Join(dir, "out")
	err = os.WriteFile(script, []byte(`
local root, out = os.getenv('GODA_FILER_ROOT'), os.getenv('GODA_FILER_OUT')
package.path = root .. '/lua/?.lua;' .. root .. '/lua/?/init.lua;' .. package.path
local host = require('goda_filer.host')
math.randomseed(1)
local words = { 'a', 'b', 'c', 'd', '' }
local function text()
  local l = {}
  for i = 1, math.random(0, 8) do
    l[i] = words[math.random(#words)]
  end
  return #l == 0 and '' or table.concat(l, '\n') .. '\n'
end
local f = assert(io.open(out, 'w'))
for _ = 1, 500 do
  local a, b = text(), text()
  local hunks = {}
  for _, h in ipairs(host.diff_indices(a, b)) do
    hunks[#hunks + 1] = table.concat(h, ',')
  end
  f:write(table.concat(hunks, ' '), '\n')
end
f:close()
`), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	run := func(name string, cmd *exec.Cmd) string {
		cmd.Env = append(os.Environ(), "GODA_FILER_ROOT="+root(t), "GODA_FILER_OUT="+out+"."+name)
		cmd.Dir = dir
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, b)
		}
		b, err := os.ReadFile(out + "." + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	want := run("nvim", exec.Command(nvim, "--clean", "--headless", "-l", script))
	t.Logf("pairs: %d, with a change: %d", strings.Count(want, "\n"), strings.Count(want, ",")/4)
	got := run("vim", exec.Command(vim, "-N", "-u", "NONE", "-i", "NONE", "-n", "-es",
		"-c", "set encoding=utf-8 rtp^="+root(t), "-c", "luafile "+script, "-c", "qa!"))
	if got != want {
		g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := range min(len(g), len(w)) {
			if g[i] != w[i] {
				t.Fatalf("pair %d: Vim %q, Neovim %q", i+1, g[i], w[i])
			}
		}
		t.Fatalf("Vim gave %d pairs, Neovim %d", len(g), len(w))
	}
}
