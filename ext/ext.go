package ext

import (
	"fmt"
	"maps"
	"reflect"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
)

// TODO: Make an ExtensionRegistry?
//
//nolint:gochecknoglobals
var (
	mx         sync.RWMutex
	extensions = make(map[ExtensionType]map[string]*Extension)
)

// ExtensionType is the type of all supported k6 extensions.
type ExtensionType uint8

// All supported k6 extension types.
const (
	JSExtension ExtensionType = iota + 1
	OutputExtension
	SecretSourceExtension
	SubcommandExtension
)

func (e ExtensionType) String() string {
	var s string
	switch e {
	case JSExtension:
		s = "js"
	case OutputExtension:
		s = "output"
	case SecretSourceExtension:
		s = "secret-source"
	case SubcommandExtension:
		s = "subcommand"
	}
	return s
}

// Extension is a generic container for any k6 extension.
type Extension struct {
	Name, Path, Version string
	Type                ExtensionType
	Module              any
}

func (e Extension) String() string {
	return fmt.Sprintf("%s %s, %s [%s]", e.Path, e.Version, e.Name, e.Type)
}

// Register a new extension with the given name and type. This function will
// panic if an unsupported extension type is provided, or if an extension of the
// same type and name is already registered.
func Register(name string, typ ExtensionType, mod any) {
	mx.Lock()
	defer mx.Unlock()

	exts, ok := extensions[typ]
	if !ok {
		panic(fmt.Sprintf("unsupported extension type: %T", typ))
	}

	if _, ok := exts[name]; ok {
		panic(fmt.Sprintf("extension already registered: %s", name))
	}

	path, version := extractModuleInfo(mod)

	exts[name] = &Extension{
		Name:    name,
		Type:    typ,
		Module:  mod,
		Path:    path,
		Version: version,
	}
}

// Get returns all extensions of the specified type.
func Get(typ ExtensionType) map[string]*Extension {
	mx.RLock()
	defer mx.RUnlock()

	exts, ok := extensions[typ]
	if !ok {
		panic(fmt.Sprintf("unsupported extension type: %T", typ))
	}

	result := make(map[string]*Extension, len(exts))

	maps.Copy(result, exts)

	return result
}

// GetAll returns all extensions, sorted by their import path and name.
func GetAll() []*Extension {
	mx.RLock()
	defer mx.RUnlock()

	var result []*Extension
	for _, group := range extensions {
		for _, e := range group {
			// Built-in secret sources use the same registry as external sources.
			if e.Type == SecretSourceExtension && (e.Path == "go.k6.io/k6/v2" ||
				strings.HasPrefix(e.Path, "go.k6.io/k6/v2/internal/secretsource/")) {
				continue
			}
			result = append(result, e)
		}
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].Path == result[j].Path {
			return result[i].Name < result[j].Name
		}
		return result[i].Path < result[j].Path
	})

	return result
}

// extractModuleInfo attempts to return the package path and version of the Go
// module that created the given value.
func extractModuleInfo(mod any) (path, version string) {
	t := reflect.TypeOf(mod)

	switch t.Kind() {
	case reflect.Pointer:
		if t.Elem() != nil {
			path = t.Elem().PkgPath()
		}
	case reflect.Func:
		path = runtime.FuncForPC(reflect.ValueOf(mod).Pointer()).Name()
	default:
		return path, version
	}

	buildInfo, ok := debug.ReadBuildInfo()
	if !ok {
		return path, version
	}

	for _, dep := range buildInfo.Deps {
		depPath := strings.TrimSpace(dep.Path)
		if strings.HasPrefix(path, depPath) {
			if dep.Replace != nil {
				return depPath, dep.Replace.Version
			}
			return depPath, dep.Version
		}
	}

	return path, version
}

func init() {
	extensions[JSExtension] = make(map[string]*Extension)
	extensions[OutputExtension] = make(map[string]*Extension)
	extensions[SecretSourceExtension] = make(map[string]*Extension)
	extensions[SubcommandExtension] = make(map[string]*Extension)
}
