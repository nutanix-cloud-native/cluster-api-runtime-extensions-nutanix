// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package vsphere

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// quickStartYAMLStrings are clusterctl text inputs. Counts and the Kubernetes
// version stay raw so they keep their YAML types.
var quickStartYAMLStrings = map[string]struct{}{
	"CLUSTER_NAME":              {},
	"CONTROL_PLANE_ENDPOINT_IP": {},
	"VSPHERE_DATACENTER":        {},
	"VSPHERE_NETWORK":           {},
	"VSPHERE_PASSWORD":          {},
	"VSPHERE_SERVER":            {},
	"VSPHERE_TEMPLATE":          {},
	"VSPHERE_TLS_THUMBPRINT":    {},
	"VSPHERE_USERNAME":          {},
}

// SubstituteQuickStart replaces ${VAR} placeholders in the vSphere quick-start.
// Text values are written as double-quoted YAML scalars first, so a later YAML
// parse returns the original string. clusterctl substitutes the raw text and
// will change a backslash or quote before that parse.
func SubstituteQuickStart(template string, values map[string]string) (string, error) {
	var b strings.Builder
	rest := template
	for {
		start := strings.Index(rest, "${")
		if start < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:start])
		rest = rest[start+2:]
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return "", fmt.Errorf("unclosed placeholder at %q", rest)
		}
		name := rest[:end]
		rest = rest[end+1:]

		quoted := false
		if strings.HasSuffix(b.String(), `"`) {
			current := b.String()
			b.Reset()
			b.WriteString(current[:len(current)-1])
			quoted = true
		}

		value, ok := values[name]
		if !ok {
			return "", fmt.Errorf("quick-start variable %s is not set", name)
		}
		if name == "CLUSTER_NAME" && strings.HasPrefix(rest, "-vsphere-credentials") {
			rest = strings.TrimPrefix(rest, "-vsphere-credentials")
			value += "-vsphere-credentials"
		}
		if quoted {
			if !strings.HasPrefix(rest, `"`) {
				return "", fmt.Errorf("placeholder ${%s} is missing its closing quote", name)
			}
			rest = rest[1:]
		}

		if _, isString := quickStartYAMLStrings[name]; isString {
			scalar, err := yamlDoubleQuoted(value)
			if err != nil {
				return "", err
			}
			b.WriteString(scalar)
			continue
		}
		b.WriteString(value)
	}
	return b.String(), nil
}

func yamlDoubleQuoted(value string) (string, error) {
	node := &yaml.Node{}
	node.SetString(value)
	node.Style = yaml.DoubleQuotedStyle
	raw, err := yaml.Marshal(node)
	if err != nil {
		return "", fmt.Errorf("encode YAML scalar: %w", err)
	}
	return strings.TrimRight(string(raw), "\n"), nil
}
