package policy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"go.yaml.in/yaml/v3"
)

// Runtime-policy YAML loading is the only place the engine is allowed to use
// a YAML library (read-only comparison of the running OpenClash config). The
// library is never used for secrets.yaml parsing and never re-serialises a
// template. Every entry point is fail-closed: 4 MiB input cap, bounded alias
// expansion and no partial documents.

const (
	// MaxRuntimePolicyBytes is the hard input ceiling for runtime configs.
	MaxRuntimePolicyBytes = 4 << 20
	// MaxYAMLAliases caps anchor/alias use to defeat alias bombs.
	MaxYAMLAliases = 64
)

// ErrRuntimePolicyTooLarge is returned for oversized runtime configs.
var ErrRuntimePolicyTooLarge = fmt.Errorf("运行态配置超过 %d MiB 安全上限", MaxRuntimePolicyBytes>>20)

// LoadRuntimePolicyFile reads and parses a runtime OpenClash YAML config with
// all safety limits applied. It returns the document root node.
func LoadRuntimePolicyFile(path string) (*yaml.Node, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxRuntimePolicyBytes+1))
	if err != nil {
		return nil, err
	}
	return ParseRuntimePolicy(data)
}

// ParseRuntimePolicy parses already-read runtime YAML bytes with the same
// limits. Alias expansion is guarded by the yaml/v3 decoder and additionally
// capped after decode so a document with an excessive number of aliases is
// rejected even when expansion itself stays linear.
func ParseRuntimePolicy(data []byte) (*yaml.Node, error) {
	return ParseRuntimePolicyWithLimit(data, MaxRuntimePolicyBytes)
}

// ParseRuntimePolicyWithLimit is the single bounded yaml/v3 entry point. The
// only allowed variation is the byte ceiling: runtime policy documents use the
// approved 4 MiB cap, while auxiliary provider files keep the Ruby reference's
// 10 MiB cap. The 64-alias ceiling always applies.
func ParseRuntimePolicyWithLimit(data []byte, maxBytes int) (*yaml.Node, error) {
	if len(data) > maxBytes {
		if maxBytes == MaxRuntimePolicyBytes {
			return nil, ErrRuntimePolicyTooLarge
		}
		return nil, fmt.Errorf("运行态配置超过 %d MiB 安全上限", maxBytes>>20)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("运行态配置为空")
		}
		return nil, err
	}
	aliases := countYAMLAliases(&root)
	if aliases > MaxYAMLAliases {
		return nil, fmt.Errorf("运行态配置 YAML 别名数量超限: %d > %d", aliases, MaxYAMLAliases)
	}
	if root.Kind == 0 {
		return nil, errors.New("运行态配置为空")
	}
	return &root, nil
}

func countYAMLAliases(node *yaml.Node) int {
	if node == nil {
		return 0
	}
	n := 0
	if node.Kind == yaml.AliasNode {
		n++
	}
	for _, child := range node.Content {
		n += countYAMLAliases(child)
	}
	return n
}

// YKind is the node kind of a BoundedNode.
type YKind uint8

// BoundedNode kinds.
const (
	YScalar YKind = iota + 1
	YMap
	YSeq
)

// BoundedNode is a plain, reflect-free view of one YAML node handed to the
// v4 domain packages: they never see yaml/v3 types. Mapping keys are unique
// plain scalars kept in document order.
type BoundedNode struct {
	Kind  YKind
	Tag   string // short tag (!!str, !!int, !!bool, !!null, !!map, !!seq)
	Value string
	// Scalars dominate rendered policies. Only collection nodes own slices.
	children *boundedChildren
}

type boundedChildren struct {
	keys   []string
	values []*BoundedNode
}

// Keys and Vals expose a mapping in source order. Items exposes a
// sequence. A scalar has neither, and a sequence is never a mapping.
func (n *BoundedNode) Keys() []string {
	if n == nil || n.Kind != YMap || n.children == nil {
		return nil
	}
	return n.children.keys
}
func (n *BoundedNode) Vals() []*BoundedNode {
	if n == nil || n.Kind != YMap || n.children == nil {
		return nil
	}
	return n.children.values
}
func (n *BoundedNode) Items() []*BoundedNode {
	if n == nil || n.Kind != YSeq || n.children == nil {
		return nil
	}
	return n.children.values
}

// ScalarMapping builds a synthetic mapping for normalized endpoint checks.
// Wire data must always go through ParseBoundedYAML.
func ScalarMapping(fields [][2]string) *BoundedNode {
	c := &boundedChildren{keys: make([]string, len(fields)), values: make([]*BoundedNode, len(fields))}
	for i, kv := range fields {
		c.keys[i] = kv[0]
		c.values[i] = &BoundedNode{Kind: YScalar, Value: kv[1]}
	}
	return &BoundedNode{Kind: YMap, children: c}
}

// maxBoundedDepth caps nesting so a hostile document cannot recurse deeply.
const maxBoundedDepth = 32

// ParseBoundedYAML is the bounded entry for the v4 domain packages. It keeps
// the runtime ceilings (maxBytes is clamped to 4 MiB, maxAliases to 64) and
// additionally fails closed on: more than one document, anchors or aliases
// beyond maxAliases (0 forbids every anchor, alias and merge key), duplicate
// or non-scalar mapping keys and nesting deeper than 32 levels.
func ParseBoundedYAML(data []byte, maxBytes, maxAliases int) (*BoundedNode, error) {
	if maxBytes <= 0 || maxBytes > MaxRuntimePolicyBytes {
		maxBytes = MaxRuntimePolicyBytes
	}
	if maxAliases < 0 || maxAliases > MaxYAMLAliases {
		maxAliases = MaxYAMLAliases
	}
	if len(data) > maxBytes {
		return nil, errors.New("YAML 文档超过大小上限")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		return nil, errors.New("YAML 文档无法解析")
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("YAML 只允许单个文档")
	}
	if len(root.Content) != 1 {
		return nil, errors.New("YAML 文档为空")
	}
	if n := countYAMLAliases(&root); n > maxAliases || (maxAliases == 0 && hasAnchor(&root)) {
		return nil, errors.New("YAML 别名或锚点超限")
	}
	return toBounded(root.Content[0], 0)
}

func hasAnchor(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	if n.Anchor != "" || n.Kind == yaml.AliasNode || (n.Kind == yaml.ScalarNode && n.Value == "<<" && n.ShortTag() == "!!merge") {
		return true
	}
	for _, c := range n.Content {
		if hasAnchor(c) {
			return true
		}
	}
	return false
}

func toBounded(n *yaml.Node, depth int) (*BoundedNode, error) {
	if depth > maxBoundedDepth {
		return nil, errors.New("YAML 嵌套过深")
	}
	out := &BoundedNode{Tag: n.ShortTag()}
	switch n.Kind {
	case yaml.ScalarNode:
		out.Kind, out.Value = YScalar, n.Value
	case yaml.SequenceNode:
		out.Kind = YSeq
		out.children = &boundedChildren{}
		out.children.values = make([]*BoundedNode, 0, len(n.Content))
		for _, c := range n.Content {
			b, err := toBounded(c, depth+1)
			if err != nil {
				return nil, err
			}
			out.children.values = append(out.children.values, b)
		}
	case yaml.MappingNode:
		out.Kind = YMap
		out.children = &boundedChildren{}
		fields := len(n.Content) / 2
		out.children.keys = make([]string, 0, fields)
		out.children.values = make([]*BoundedNode, 0, fields)
		// Most provider and rule mappings are small. Compare against keys
		// already emitted, keeping a bounded linear pass for wide maps.
		var seen map[string]bool
		if fields > 12 {
			seen = make(map[string]bool, fields)
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" || seen[k.Value] || seen == nil && slices.Contains(out.children.keys, k.Value) {
				return nil, errors.New("YAML 映射键非法或重复")
			}
			if seen != nil {
				seen[k.Value] = true
			}
			v, err := toBounded(n.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			out.children.keys, out.children.values = append(out.children.keys, k.Value), append(out.children.values, v)
		}
	default:
		return nil, errors.New("YAML 节点类型不受支持")
	}
	return out, nil
}

// RuntimePolicyRootMap returns the top-level mapping node, or an error when
// the document is not a single mapping.
func RuntimePolicyRootMap(root *yaml.Node) (*yaml.Node, error) {
	if root == nil || len(root.Content) == 0 {
		return nil, errors.New("运行态配置为空文档")
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return nil, errors.New("运行态配置根节点不是映射")
	}
	return doc, nil
}
