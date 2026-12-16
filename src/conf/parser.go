package conf

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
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
	masked, mask, err := maskTemplates(content)
	if err != nil {
		return nil, err
	}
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
		key := mask.restore(doc.Vars.Content[i].Value)
		val := doc.Vars.Content[i+1]
		data := p.templateData(vars)

		var raw string
		var isShell bool
		switch val.Kind {
		case yaml.ScalarNode:
			raw = mask.restore(val.Value)
		case yaml.MappingNode:
			shCmd := ""
			found := false
			for j := 0; j+1 < len(val.Content); j += 2 {
				if mask.restore(val.Content[j].Value) == "sh" {
					shCmd = mask.restore(val.Content[j+1].Value)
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

// templateMask keeps original template actions and the token prefix used to
// replace them while previewing the YAML structure.
type templateMask struct {
	prefix  string
	actions []string
}

func (m *templateMask) token(i int) string {
	return fmt.Sprintf("%s%dX", m.prefix, i)
}

func (m *templateMask) restore(content string) string {
	for i, action := range m.actions {
		content = strings.ReplaceAll(content, m.token(i), action)
	}
	return content
}

// maskTemplates replaces template actions with plain YAML-safe tokens and
// returns their originals so values can be restored after preview parsing. It
// scans Go template actions instead of using a regex so }} inside quoted
// strings or comments does not terminate an action early, and picks a token
// prefix absent from the original content.
func maskTemplates(content string) (string, *templateMask, error) {
	prefix := "P2RTEMPLATEPLACEHOLDER"
	for strings.Contains(content, prefix) {
		prefix += "X"
	}
	mask := &templateMask{prefix: prefix}

	var out strings.Builder
	for i := 0; i < len(content); {
		if strings.HasPrefix(content[i:], "{{") {
			end, ok := findTemplateActionEnd(content, i+2)
			if !ok {
				return "", nil, fmt.Errorf("unclosed template action")
			}
			token := mask.token(len(mask.actions))
			mask.actions = append(mask.actions, content[i:end])
			out.WriteString(token)
			i = end
			continue
		}
		out.WriteByte(content[i])
		i++
	}
	return out.String(), mask, nil
}

// findTemplateActionEnd returns the index just after the closing }} of the
// action starting at start, respecting quoted strings and comments.
func findTemplateActionEnd(content string, start int) (int, bool) {
	// A comment action ends at */ followed by optional trim/whitespace and }}.
	i := start
	if i < len(content) && content[i] == '-' {
		i++
	}
	for i < len(content) && isTemplateSpace(content[i]) {
		i++
	}
	if strings.HasPrefix(content[i:], "/*") {
		closeIdx := strings.Index(content[i+2:], "*/")
		if closeIdx < 0 {
			return 0, false
		}
		j := i + 2 + closeIdx + 2
		for j < len(content) && (isTemplateSpace(content[j]) || content[j] == '-') {
			j++
		}
		if strings.HasPrefix(content[j:], "}}") {
			return j + 2, true
		}
		return 0, false
	}

	var quote byte
	for ; i < len(content); i++ {
		c := content[i]
		if quote != 0 {
			if quote == '`' {
				if c == '`' {
					quote = 0
				}
				continue
			}
			if c == '\\' && i+1 < len(content) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '}':
			if i+1 < len(content) && content[i+1] == '}' {
				return i + 2, true
			}
		}
	}
	return 0, false
}

func isTemplateSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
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
	}
	return data
}

// render executes a Go text template with the provided data.
func (p *Parser) render(content string, data map[string]interface{}) (string, error) {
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
	masked, mask, err := maskTemplates(content)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(masked), &root); err != nil {
		return nil, err
	}
	if root.Kind == 0 || len(root.Content) == 0 {
		return []byte(masked), nil
	}
	if err := p.renderNode(&root, p.templateData(vars), mask); err != nil {
		return nil, err
	}
	return yaml.Marshal(&root)
}

// renderNode walks a YAML node tree and renders template actions in scalar
// keys and values.
func (p *Parser) renderNode(node *yaml.Node, data map[string]interface{}, mask *templateMask) error {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range node.Content {
			if err := p.renderNode(child, data, mask); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			if err := p.renderNode(node.Content[i], data, mask); err != nil {
				return err
			}
			if err := p.renderNode(node.Content[i+1], data, mask); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		restored := mask.restore(node.Value)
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
