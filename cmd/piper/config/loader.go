package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	mapstructure "github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

// replacedKeys are keys of earlier versions, with what is set now.
var replacedKeys = map[string]string{
	"server.retention.notebook_history_ttl": "set server.retention.record_ttl, which is for all records",
	"server.retention.service_history_ttl":  "set server.retention.record_ttl, which is for all records",
}

func envName(key string) string { return "PIPER_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_")) }

type Loader struct {
	v       *viper.Viper
	mu      sync.Mutex
	loadMu  sync.Mutex
	path    string
	loaded  bool
	readErr error
	cached  *RootConfig
	loadErr error
	// podTemplate is runtime.pod_template with its keys as written.
	podTemplate map[string]any
}

func NewLoader() *Loader {
	v := viper.New()
	v.SetEnvPrefix("PIPER")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	l := &Loader{v: v}
	registerDefaults(v, reflect.ValueOf(Defaults()), "")
	for _, key := range schemaKeys(reflect.TypeOf(RootConfig{}), "") {
		_ = v.BindEnv(key)
	}
	return l
}

// DefaultConfigPath is project-relative and uses the host OS path separator.
// Piper never searches the user's home directory implicitly.
func DefaultConfigPath() string {
	return "." + string(os.PathSeparator) + filepath.Join("config", "piper.yaml")
}

func (l *Loader) SetConfigFile(path string) { l.path = path }

func (l *Loader) Read() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.loaded {
		return l.readErr
	}
	l.loaded = true
	for key, instead := range replacedKeys {
		if _, set := os.LookupEnv(envName(key)); set {
			l.readErr = fmt.Errorf("config: %s is gone: %s", envName(key), instead)
			return l.readErr
		}
	}
	if l.path != "" {
		if err := l.strictFile(l.path); err != nil {
			l.readErr = err
			return err
		}
		l.v.SetConfigFile(l.path)
		if err := l.v.ReadInConfig(); err != nil {
			l.readErr = fmt.Errorf("config: %w", err)
			return l.readErr
		}
		return nil
	}
	defaultPath := DefaultConfigPath()
	if _, err := os.Stat(defaultPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		l.readErr = fmt.Errorf("config: inspect %s: %w", defaultPath, err)
		return l.readErr
	}
	if err := l.strictFile(defaultPath); err != nil {
		l.readErr = err
		return err
	}
	l.v.SetConfigFile(defaultPath)
	if err := l.v.ReadInConfig(); err != nil {
		l.readErr = fmt.Errorf("config: %w", err)
		return l.readErr
	}
	return nil
}

func (l *Loader) Load() (RootConfig, error) {
	l.loadMu.Lock()
	defer l.loadMu.Unlock()
	if l.cached != nil || l.loadErr != nil {
		if l.cached == nil {
			return RootConfig{}, l.loadErr
		}
		return *l.cached, l.loadErr
	}
	if err := l.Read(); err != nil {
		l.loadErr = err
		return RootConfig{}, err
	}
	cfg := Defaults()
	err := l.v.Unmarshal(&cfg, viper.DecodeHook(mapstructure.ComposeDecodeHookFunc(
		mapstructure.StringToTimeDurationHookFunc(), jsonHook(),
	)))
	if err != nil {
		l.loadErr = fmt.Errorf("config: %w", err)
		return RootConfig{}, l.loadErr
	}
	if cfg.Version != 4 {
		l.loadErr = fmt.Errorf("config: version must be 4")
		return RootConfig{}, l.loadErr
	}
	cfg.Runtime.PodTemplate = l.podTemplate
	l.cached = &cfg
	return cfg, nil
}

func (l *Loader) Sources() map[string]string {
	out := make(map[string]string)
	for _, key := range schemaKeys(reflect.TypeOf(RootConfig{}), "") {
		if _, ok := os.LookupEnv(envName(key)); ok {
			out[key] = "environment"
			continue
		}
		if l.v.InConfig(key) {
			out[key] = "config"
			continue
		}
		out[key] = "default"
	}
	return out
}

func (l *Loader) strictFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config: read %s: %w", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("config file %s: %w", path, err)
	}
	if len(doc.Content) > 0 {
		if err := validateYAMLNode(doc.Content[0], reflect.TypeOf(RootConfig{}), ""); err != nil {
			return fmt.Errorf("config file %s: %w", path, err)
		}
	}
	var cfg RootConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return fmt.Errorf("config file %s: %w", path, err)
	}
	if cfg.Version != 4 {
		return fmt.Errorf("config file %s: version must be 4", path)
	}
	l.podTemplate = cfg.Runtime.PodTemplate
	return nil
}

func validateYAMLNode(node *yaml.Node, typ reflect.Type, prefix string) error {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ == reflect.TypeOf(time.Duration(0)) {
		return nil
	}
	switch typ.Kind() {
	case reflect.Struct:
		if node.Kind != yaml.MappingNode {
			return nil
		}
		fields := make(map[string]reflect.Type, typ.NumField())
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			name := strings.Split(f.Tag.Get("yaml"), ",")[0]
			if name != "" && name != "-" {
				fields[name] = f.Type
			}
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			name := node.Content[i].Value
			childType, ok := fields[name]
			path := name
			if prefix != "" {
				path = prefix + "." + name
			}
			if !ok {
				if instead := replacedKeys[path]; instead != "" {
					return fmt.Errorf("%s is gone: %s", path, instead)
				}
				return fmt.Errorf("unknown key %s", path)
			}
			if err := validateYAMLNode(node.Content[i+1], childType, path); err != nil {
				return err
			}
		}
	case reflect.Slice:
		if node.Kind == yaml.SequenceNode {
			for _, child := range node.Content {
				if err := validateYAMLNode(child, typ.Elem(), prefix); err != nil {
					return err
				}
			}
		}
	case reflect.Map:
		return nil
	default:
		return nil
	}
	return nil
}

func jsonHook() mapstructure.DecodeHookFuncType {
	return func(from, to reflect.Type, data any) (any, error) {
		if from.Kind() != reflect.String || (to.Kind() != reflect.Slice && to.Kind() != reflect.Map) {
			return data, nil
		}
		if strings.TrimSpace(data.(string)) == "" {
			return reflect.Zero(to).Interface(), nil
		}
		out := reflect.New(to)
		if err := json.Unmarshal([]byte(data.(string)), out.Interface()); err != nil {
			return nil, err
		}
		return out.Elem().Interface(), nil
	}
}

func registerDefaults(v *viper.Viper, value reflect.Value, prefix string) {
	t := value.Type()
	for i := 0; i < value.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("mapstructure"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		key := name
		if prefix != "" {
			key = prefix + "." + name
		}
		fv := value.Field(i)
		if fv.Kind() == reflect.Pointer && !fv.IsNil() {
			registerDefaults(v, fv.Elem(), key)
			continue
		}
		if fv.Kind() == reflect.Pointer {
			registerDefaults(v, reflect.New(fv.Type().Elem()).Elem(), key)
			continue
		}
		if fv.Type() != reflect.TypeOf(time.Duration(0)) && fv.Kind() == reflect.Struct {
			registerDefaults(v, fv, key)
			continue
		}
		v.SetDefault(key, fv.Interface())
	}
}

func schemaKeys(t reflect.Type, prefix string) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("mapstructure"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		key := name
		if prefix != "" {
			key = prefix + "." + name
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft == reflect.TypeOf(time.Duration(0)) || ft.Kind() != reflect.Struct {
			out = append(out, key)
			continue
		}
		out = append(out, schemaKeys(ft, key)...)
	}
	return out
}
