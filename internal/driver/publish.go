package driver

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"kelp/internal/core"
	"kelp/internal/opt"
	"kelp/internal/syntax"
	"kelp/internal/types"
)

// A module of a project publishes code in a step of its own, from its source with
// only the bodies that others take, so that an edit of another body makes none of
// them again. The Nix library finds these by the text and gives them to the modules
// that mention them, however indirectly (nix/steps.nix); internal/opt says which it
// takes. A shipped module does it in its api step, which has all of it.

// publishedPart is the output of the publish step, described by its
// published.json. The code is in publishedFile, as in the output of an api step.
type publishedPart struct {
	Module     string   `json:"module"`
	Deps       []string `json:"deps"` // api outputs, of what the code mentions
	GoPackages string   `json:"goPackages,omitempty"`
	Project    string   `json:"project,omitempty"`
}

const (
	publishedMeta = "published.json"
	publishedFile = "published"
)

func readPublished(dir string) (*publishedPart, error) {
	data, err := os.ReadFile(filepath.Join(dir, publishedMeta))
	if err != nil {
		return nil, err
	}
	p := &publishedPart{}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, publishedMeta), err)
	}
	return p, nil
}

// publishedBelow reads the code that a step may take from others: that of the
// shipped modules among deps, and what it was given.
func (b *moduleBuild) publishedBelow(deps []*artifact) ([]*core.Module, error) {
	files := []string{}
	for _, d := range deps {
		if isShipped(d.Module) {
			files = append(files, filepath.Join(d.dir, publishedFile))
		}
	}
	for _, dir := range b.published {
		files = append(files, filepath.Join(dir, publishedFile))
	}
	out, errs := make([]*core.Module, len(files)), make([]error, len(files))
	parallel(len(files), 4, func(i int) {
		data, err := os.ReadFile(files[i])
		if err == nil {
			out[i], err = opt.Decode(data)
		}
		errs[i] = err
	})
	if i := slices.IndexFunc(errs, func(err error) bool { return err != nil }); i >= 0 {
		return nil, errs[i]
	}
	return out, nil
}

// publish writes what other modules take of the module's code.
func (c *compiled) publish() ([]byte, error) {
	m := c.s.expanded(c.u)
	if m == nil {
		return nil, c.fail()
	}
	without, methods := map[string]bool{}, map[types.InstanceID][]string{}
	for _, d := range c.u.ast.Decls {
		switch d := d.(type) {
		case *syntax.FuncDecl:
			without[d.Name.Text] = absentBlock(d.Body)
		case *syntax.ConstDecl:
			without[d.Name.Text] = isAbsent(d.Value)
		}
	}
	for _, a := range c.absentMethods(c.u.ast) {
		methods[a.id] = append(methods[a.id], a.name)
	}
	return opt.Encode(opt.Publish(opt.Without(m, without, methods)))
}

func (b *moduleBuild) publishStep() error {
	a, err := readArtifact(b.api)
	if err != nil {
		return err
	}
	src := &source{module: a.Module, file: a.File}
	if src.src, err = os.ReadFile(b.source); err != nil {
		return err
	}
	deps, err := closure(append(slices.Clone(b.deps), a.Deps...))
	if err != nil {
		return err
	}
	c, err := b.front(src, deps, b.project, b.goPackages, false, true, coreAlone)
	if err != nil {
		return err
	}
	if c.u.fingerprint != a.fp {
		return notOfFile(src.file)
	}
	data, err := c.publish()
	if err != nil {
		return err
	}
	meta, err := json.MarshalIndent(&publishedPart{Module: a.Module, Deps: append(slices.Clone(b.deps), b.api), GoPackages: b.goPackages, Project: b.project}, "", "  ")
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{publishedMeta: meta, publishedFile: data, reducedFile: src.src} {
		if err := os.WriteFile(filepath.Join(b.out, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// calledElsewhere are what the module's api package and its generic one call, by
// the names of Go. The optimizer leaves out other functions that nothing calls any
// more.
func (b *moduleBuild) calledElsewhere(api []byte) (map[string]bool, error) {
	out, err := mentionedNames(api)
	if err != nil || b.ownGeneric == "" {
		return out, err
	}
	src, err := os.ReadFile(filepath.Join(b.ownGeneric, goFileName))
	if err != nil {
		return nil, err
	}
	more, err := mentionedNames(src)
	maps.Copy(out, more)
	return out, err
}
