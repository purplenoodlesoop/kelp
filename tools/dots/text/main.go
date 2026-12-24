// Command text rewrites the Kelp in backticks of documentation, where no types
// are known: Module.f(x, y) becomes x.f(y) when f is of Std or Lib and takes a
// value of its module's type first. What it prints has to be read.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"kelp/internal/syntax"
)

var known = map[string]string{} // as written -> the name after the dot

func head(t syntax.Type) string {
	switch t := t.(type) {
	case *syntax.TypeName:
		return t.Name.Name
	case *syntax.TypeVar:
		return "*" + t.Name
	}
	return ""
}

func learn(root string) {
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".kelp") {
			return nil
		}
		src, _ := os.ReadFile(path)
		m, _ := syntax.Parse(path, src)
		mod := strings.TrimSuffix(filepath.Base(path), ".kelp")
		own := map[string]bool{mod: true}
		for _, d := range m.Decls {
			if t, ok := d.(*syntax.TypeDecl); ok && t.Kind != syntax.TypeAlias {
				own[t.Name.Text] = true
			}
		}
		for _, d := range m.Decls {
			switch d := d.(type) {
			case *syntax.FuncDecl:
				if len(d.Params) == 0 || syntax.IsPrivateName(d.Name.Text) {
					continue
				}
				h := head(d.Params[0].Type)
				if mod == "Prelude" {
					if own[h] {
						known[d.Name.Text] = d.Name.Text
					}
				} else if own[h] || mod == "Chan" {
					known[mod+"."+d.Name.Text] = d.Name.Text
				}
			case *syntax.ClassDecl:
				for _, f := range d.Methods {
					if len(f.Params) > 0 && d.Param != nil && head(f.Params[0].Type) == "*"+d.Param.Name {
						known[d.Name.Text+"."+f.Name.Text] = f.Name.Text
					}
				}
			}
		}
		return nil
	})
}

type edit struct {
	from, to int
	text     string
}

func subject(x syntax.Expr) bool {
	switch x := x.(type) {
	case *syntax.Ident:
		return !x.Name.IsUpper()
	case *syntax.Select:
		return subject(x.X)
	case *syntax.Call, *syntax.Pipe, *syntax.StringLit, *syntax.InterpString, *syntax.Array:
		return true
	}
	return false
}

func walk(v reflect.Value, f func(any)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return
		}
		if v.Kind() == reflect.Pointer && v.CanInterface() {
			f(v.Interface())
		}
		walk(v.Elem(), f)
	case reflect.Struct:
		for i := range v.NumField() {
			if n := v.Type().Field(i).Name; v.Type().Field(i).IsExported() && n != "Pipes" && n != "Comments" && n != "Dot" {
				walk(v.Field(i), f)
			}
		}
	case reflect.Slice:
		for i := range v.Len() {
			walk(v.Index(i), f)
		}
	}
}

func rewrite(code string) (string, bool) {
	for _, w := range [][2]string{{"T f() {\n  x = ", "\n}\n"}, {"T f() {\n", "\n  0\n}\n"}, {"", "\n"}} {
		src := w[0] + code + w[1]
		m, ds := syntax.Parse("x", []byte(src))
		if len(ds) > 0 {
			continue
		}
		var es []edit
		walk(reflect.ValueOf(m), func(n any) {
			switch c := n.(type) {
			case *syntax.Call:
				id, ok := c.Fn.(*syntax.Ident)
				if !ok || len(c.Args) == 0 || c.Args[0].Name != nil || c.Spread != nil {
					return
				}
				name, ok := known[id.Name.String()]
				if !ok || !subject(c.Args[0].Value) {
					return
				}
				sub := c.Args[0].Value.Span()
				es = append(es, edit{c.Range.Start.Offset, sub.Start.Offset, ""})
				if len(c.Args) > 1 {
					es = append(es, edit{sub.End.Offset, c.Args[1].Span().Start.Offset, "." + name + "("})
				} else {
					es = append(es, edit{sub.End.Offset, c.Range.End.Offset, "." + name + "()"})
				}
			case *syntax.Pipe:
				fn := c.Right
				call, isCall := fn.(*syntax.Call)
				if isCall {
					fn = call.Fn
				}
				id, ok := fn.(*syntax.Ident)
				if !ok || !subject(c.Left) {
					return
				}
				if name, ok := known[id.Name.String()]; ok {
					end := "." + name
					if !isCall {
						end += "()"
					}
					es = append(es, edit{c.Left.Span().End.Offset, fn.Span().End.Offset, end})
				}
			}
		})
		if len(es) == 0 {
			return code, false
		}
		sort.SliceStable(es, func(i, j int) bool { return es[i].from < es[j].from || es[i].from == es[j].from && es[i].to < es[j].to })
		out, at := "", 0
		for _, e := range es {
			if e.from < at {
				return code, false
			}
			out += src[at:e.from] + e.text
			at = e.to
		}
		out += src[at:]
		return out[len(w[0]) : len(out)-len(w[1])], true
	}
	return code, false
}

var inline = regexp.MustCompile("`[^`\n]+`")

func main() {
	learn("std/Std")
	learn("lib/Lib")
	for _, file := range os.Args[1:] {
		b, err := os.ReadFile(file)
		if err != nil {
			fmt.Println(err)
			continue
		}
		lines := strings.Split(string(b), "\n")
		kelp := strings.HasSuffix(file, ".kelp")
		fence := -1
		for i := 0; i < len(lines); i++ {
			l := lines[i]
			body, pre := l, ""
			if kelp {
				j := strings.Index(l, "//")
				if j < 0 || strings.TrimSpace(l[:j]) != "" {
					fence = -1
					continue
				}
				k := j
				for k < len(l) && l[k] == '/' {
					k++
				}
				if k < len(l) && l[k] == ' ' {
					k++
				}
				pre, body = l[:k], l[k:]
			}
			if strings.HasPrefix(strings.TrimSpace(body), "```") {
				if fence < 0 {
					fence = i
					continue
				}
				if kelp {
					var code []string
					for _, c := range lines[fence+1 : i] {
						code = append(code, strings.TrimPrefix(c, pre))
					}
					if out, ok := rewrite(strings.Join(code, "\n")); ok {
						var in []string
						for _, c := range strings.Split(out, "\n") {
							in = append(in, pre+c)
						}
						fmt.Printf("%s:%d block\n", file, fence+1)
						lines = append(append(append([]string{}, lines[:fence+1]...), in...), lines[i:]...)
						i = fence + 1 + len(in)
					}
				}
				fence = -1
				continue
			}
			if fence >= 0 {
				continue
			}
			lines[i] = pre + inline.ReplaceAllStringFunc(body, func(s string) string {
				out, ok := rewrite(s[1 : len(s)-1])
				if ok {
					fmt.Printf("%s:%d %s -> `%s`\n", file, i+1, s, out)
				}
				return "`" + out + "`"
			})
		}
		if out := strings.Join(lines, "\n"); out != string(b) {
			if err := os.WriteFile(file, []byte(out), 0o644); err != nil {
				fmt.Println(err)
			}
		}
	}
}
