package conf

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"

	"p2r/src/logger"

	yaml "gopkg.in/yaml.v3"
)

// Parser handles configuration file parsing and template expansion.
type Parser struct {
	ConfigFile string
	Lg         *logger.Logger
}

// NewParser creates a new Parser instance.
func NewParser(configFile string, lg *logger.Logger) *Parser {
	return &Parser{
		ConfigFile: pabs(configFile),
		Lg:         lg,
	}
}

// Parse reads and parses the YAML configuration file with template expansion.
func (p *Parser) Parse() (ConfigContent, error) {
	// Read config file
	p.Lg.Trace("read config", map[string]interface{}{"path": p.ConfigFile})
	content, err := os.ReadFile(p.ConfigFile)
	if err != nil {
		return ConfigContent{}, err
	}

	// Resolve top-level vars, then expand templates throughout the config.
	vars, err := p.resolveVars(string(content))
	if err != nil {
		return ConfigContent{}, err
	}

	p.Lg.Trace("expand template", map[string]interface{}{})
	expanded, err := p.renderDocument(string(content), vars)
	if err != nil {
		return ConfigContent{}, err
	}

	// Unmarshal YAML strictly so unknown fields such as a mistyped hook key
	// are rejected instead of silently ignored.
	var config ConfigContent
	p.Lg.Trace("unmarshal config", map[string]interface{}{})
	decoder := yaml.NewDecoder(bytes.NewReader(expanded))
	decoder.KnownFields(true)
	err = decoder.Decode(&config)
	if err != nil && err != io.EOF {
		return ConfigContent{}, err
	}

	p.Lg.Debug("config parsed", map[string]interface{}{"content": config})
	return config, nil
}

var (
	templateActionPattern = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	templateFieldPattern  = regexp.MustCompile(`\.[A-Za-z_][A-Za-z0-9_]*`)
)

// rawVarsDoc extracts only the top-level vars node. Templates are masked before
// unmarshalling so quoted or unquoted template expressions elsewhere in the
// config cannot make the preview parse fail.
type rawVarsDoc struct {
	Vars yaml.Node `yaml:"vars"`
}

// resolveVars resolves top-level vars in order. Scalar values are rendered as
// templates, while map values with sh run the shell command and use its
// trimmed stdout as the value. Later vars can reference earlier ones.
func (p *Parser) resolveVars(content string) (map[string]string, error) {
	vars := map[string]string{}
	masked, saved := maskTemplates(content)
	var doc rawVarsDoc
	if err := yaml.Unmarshal([]byte(masked), &doc); err != nil {
		return nil, fmt.Errorf("parse vars: %w", err)
	}
	if doc.Vars.Kind == 0 || len(doc.Vars.Content) == 0 {
		return vars, nil
	}
	if doc.Vars.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("vars must be a map")
	}

	for i := 0; i+1 < len(doc.Vars.Content); i += 2 {
		key := restoreTemplates(doc.Vars.Content[i].Value, saved)
		val := doc.Vars.Content[i+1]
		data := p.templateData(vars)

		var raw string
		var isShell bool
		switch val.Kind {
		case yaml.ScalarNode:
			raw = restoreTemplates(val.Value, saved)
		case yaml.MappingNode:
			shCmd := ""
			found := false
			for j := 0; j+1 < len(val.Content); j += 2 {
				if restoreTemplates(val.Content[j].Value, saved) == "sh" {
					shCmd = restoreTemplates(val.Content[j+1].Value, saved)
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("var %q: map value must define sh", key)
			}
			raw = shCmd
			isShell = true
		default:
			return nil, fmt.Errorf("var %q: value must be a string or a map with sh", key)
		}

		rendered, err := p.render(raw, data)
		if err != nil {
			return nil, fmt.Errorf("var %q: %w", key, err)
		}
		if isShell {
			out, err := exec.Command("sh", "-c", rendered).Output()
			if err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok && len(exitErr.Stderr) > 0 {
					return nil, fmt.Errorf("var %q: sh command failed: %s: %w", key, strings.TrimSpace(string(exitErr.Stderr)), err)
				}
				return nil, fmt.Errorf("var %q: sh command failed: %w", key, err)
			}
			rendered = strings.TrimSpace(string(out))
		}

		vars[key] = rendered
		p.Lg.Debug("resolved var", map[string]interface{}{"name": key, "value": rendered})
	}
	return vars, nil
}

// maskTemplates replaces template actions with plain YAML-safe tokens and
// returns the originals so values can be restored after preview parsing.
func maskTemplates(content string) (string, []string) {
	var saved []string
	masked := templateActionPattern.ReplaceAllStringFunc(content, func(action string) string {
		saved = append(saved, action)
		return fmt.Sprintf("P2RTEMPLATEPLACEHOLDER%dX", len(saved)-1)
	})
	return masked, saved
}

func restoreTemplates(content string, saved []string) string {
	for i, action := range saved {
		content = strings.ReplaceAll(content, fmt.Sprintf("P2RTEMPLATEPLACEHOLDER%dX", i), action)
	}
	return content
}

// templateData builds the template context from built-in paths and user vars.
func (p *Parser) templateData(vars map[string]string) map[string]interface{} {
	userData := p.getUserDataMap()
	data := map[string]interface{}{
		"confdir": filepath.Dir(p.ConfigFile),
		"CONFDIR": filepath.Dir(p.ConfigFile),
		"workdir": currentDir(),
		"WORKDIR": currentDir(),
		"home":    userData["home"],
		"HOME":    userData["home"],
		"uid":     userData["uid"],
		"UID":     userData["uid"],
		"gid":     userData["gid"],
		"GID":     userData["gid"],
		"user":    userData["username"],
		"USER":    userData["username"],
	}
	for key, value := range vars {
		data[key] = value
		data[strings.ToLower(key)] = value
	}
	return data
}

// normalizeTemplateFields lowercases field references in template actions so
// var lookups are case insensitive.
func normalizeTemplateFields(content string) string {
	return templateActionPattern.ReplaceAllStringFunc(content, func(action string) string {
		return templateFieldPattern.ReplaceAllStringFunc(action, func(field string) string {
			return strings.ToLower(field)
		})
	})
}

// render executes a Go text template with the provided data.
func (p *Parser) render(content string, data map[string]interface{}) (string, error) {
	content = normalizeTemplateFields(content)
	tmpl, err := template.New("conf").Parse(content)
	if err != nil {
		return "", err
	}
	buf := &bytes.Buffer{}
	if err := tmpl.Execute(buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// renderDocument parses the config with template actions masked, renders each
// scalar value individually, then re-marshals it. Rendering after YAML parsing
// keeps dynamic values such as shell output from changing YAML structure.
func (p *Parser) renderDocument(content string, vars map[string]string) ([]byte, error) {
	masked, saved := maskTemplates(content)
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(masked), &root); err != nil {
		return nil, err
	}
	if root.Kind == 0 || len(root.Content) == 0 {
		return []byte(masked), nil
	}
	if err := p.renderNode(&root, p.templateData(vars), saved); err != nil {
		return nil, err
	}
	return yaml.Marshal(&root)
}

// renderNode walks a YAML node tree and renders template actions in scalar
// keys and values.
func (p *Parser) renderNode(node *yaml.Node, data map[string]interface{}, saved []string) error {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range node.Content {
			if err := p.renderNode(child, data, saved); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			if err := p.renderNode(node.Content[i], data, saved); err != nil {
				return err
			}
			if err := p.renderNode(node.Content[i+1], data, saved); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		restored := restoreTemplates(node.Value, saved)
		rendered, err := p.render(restored, data)
		if err != nil {
			return err
		}
		node.Value = rendered
	}
	return nil
}

// getUserDataMap retrieves current user information.
func (p *Parser) getUserDataMap() map[string]string {
	currentUser, err := user.Current()
	if err != nil {
		// Return defaults on error instead of panic
		p.Lg.Error("failed to get current user", map[string]interface{}{"error": err})
		return map[string]string{
			"home":     "",
			"uid":      "",
			"gid":      "",
			"username": "",
			"name":     "",
		}
	}

	return map[string]string{
		"home":     currentUser.HomeDir,
		"uid":      currentUser.Uid,
		"gid":      currentUser.Gid,
		"username": currentUser.Username,
		"name":     currentUser.Name,
	}
}

// currentDir returns the current working directory.
func currentDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

// pabs returns the absolute path for a given path string.
func pabs(pathstring string) string {
	abs, err := filepath.Abs(pathstring)
	if err != nil {
		return pathstring // Return original path on error
	}
	return abs
}
