package sevendtd

import (
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type CatalogItem struct {
	ItemID      string `json:"item_id"`
	DisplayName string `json:"display_name"`
	IconName    string `json:"icon_name"`
	IconPath    string `json:"icon_path"` // "loose:<name>.png" or "atlas:<name>" or ""
	ModSource   string `json:"mod_source"`
}

type xmlNode struct {
	Tag      string
	Attrs    []xml.Attr
	Text     string
	Children []*xmlNode
}

func (n *xmlNode) getAttr(name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

func (n *xmlNode) setAttr(name, val string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name.Local == name {
			n.Attrs[i].Value = val
			return
		}
	}
	n.Attrs = append(n.Attrs, xml.Attr{Name: xml.Name{Local: name}, Value: val})
}

func (n *xmlNode) clone() *xmlNode {
	cp := &xmlNode{
		Tag:   n.Tag,
		Attrs: append([]xml.Attr(nil), n.Attrs...),
		Text:  n.Text,
	}
	for _, ch := range n.Children {
		cp.Children = append(cp.Children, ch.clone())
	}
	return cp
}

func parseXMLTree(data []byte) (*xmlNode, error) {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var stack []*xmlNode
	var root *xmlNode
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			node := &xmlNode{Tag: t.Name.Local, Attrs: append([]xml.Attr(nil), t.Attr...)}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, node)
			} else {
				root = node
			}
			stack = append(stack, node)
		case xml.CharData:
			if len(stack) > 0 {
				txt := strings.TrimSpace(string(t))
				if txt != "" {
					stack[len(stack)-1].Text += txt
				}
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if root == nil {
		return nil, fmt.Errorf("empty xml document")
	}
	return root, nil
}

var reXPathStep = regexp.MustCompile(`^([a-zA-Z0-9_]+)(?:\[@([a-zA-Z0-9_]+)=['"]([^'"]*)['"]\])?$`)

type xpathStep struct {
	tag   string
	attr  string
	value string
}

func parseXPath(expr string) (steps []xpathStep, targetAttr string, ok bool) {
	s := strings.TrimSpace(expr)
	if !strings.HasPrefix(s, "/") {
		return nil, "", false
	}
	parts := strings.Split(strings.TrimPrefix(s, "/"), "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "@") {
			if i != len(parts)-1 {
				return nil, "", false
			}
			return steps, strings.TrimPrefix(p, "@"), len(steps) > 0
		}
		m := reXPathStep.FindStringSubmatch(p)
		if m == nil {
			return nil, "", false
		}
		steps = append(steps, xpathStep{tag: m[1], attr: m[2], value: m[3]})
	}
	return steps, "", len(steps) > 0
}

func matchNode(node *xmlNode, step xpathStep) bool {
	if node.Tag != step.tag {
		return false
	}
	if step.attr == "" {
		return true
	}
	v, ok := node.getAttr(step.attr)
	return ok && v == step.value
}

func findNodes(root *xmlNode, steps []xpathStep) []*xmlNode {
	if len(steps) == 0 || !matchNode(root, steps[0]) {
		return nil
	}
	cur := []*xmlNode{root}
	for _, st := range steps[1:] {
		var next []*xmlNode
		for _, n := range cur {
			for _, ch := range n.Children {
				if matchNode(ch, st) {
					next = append(next, ch)
				}
			}
		}
		cur = next
	}
	return cur
}

func removeNodes(root *xmlNode, steps []xpathStep) int {
	if len(steps) < 2 || !matchNode(root, steps[0]) {
		return 0
	}
	parents := findNodes(root, steps[:len(steps)-1])
	last := steps[len(steps)-1]
	removed := 0
	for _, p := range parents {
		kept := p.Children[:0]
		for _, ch := range p.Children {
			if matchNode(ch, last) {
				removed++
				continue
			}
			kept = append(kept, ch)
		}
		p.Children = kept
	}
	return removed
}

func applyXPathPatch(root *xmlNode, patch *xmlNode, modName string, sources map[string]string) {
	for _, op := range patch.Children {
		xp, _ := op.getAttr("xpath")
		steps, targetAttr, ok := parseXPath(xp)
		if !ok {
			continue
		}
		switch op.Tag {
		case "append":
			targets := findNodes(root, steps)
			for _, tgt := range targets {
				for _, ch := range op.Children {
					tgt.Children = append(tgt.Children, ch.clone())
					if tgt.Tag == "items" && ch.Tag == "item" {
						if nm, ok := ch.getAttr("name"); ok && nm != "" {
							sources[nm] = modName
						}
					} else if itemName := itemNameFromSteps(steps); itemName != "" {
						sources[itemName] = modName
					}
				}
			}
		case "set":
			targets := findNodes(root, steps)
			for _, tgt := range targets {
				if targetAttr != "" {
					tgt.setAttr(targetAttr, op.Text)
				} else {
					tgt.Text = op.Text
				}
				if itemName := itemNameFromSteps(steps); itemName != "" {
					sources[itemName] = modName
				}
			}
		case "remove":
			if itemName := itemNameFromSteps(steps); itemName != "" && len(steps) > 2 {
				sources[itemName] = modName
			}
			removeNodes(root, steps)
		}
	}
}

func itemNameFromSteps(steps []xpathStep) string {
	for _, st := range steps {
		if st.tag == "item" && st.attr == "name" {
			return st.value
		}
	}
	return ""
}

// loadLocalizationDir reads legacy Localization.txt and V2/V3 Localization.csv in order.
func loadLocalizationDir(configDir string, dst map[string]string) {
	loadLocalization(filepath.Join(configDir, "Localization.txt"), dst)
	loadLocalization(filepath.Join(configDir, "Localization.csv"), dst)
}

// loadLocalization parses 7dtd CSV Localization.{txt,csv} preferring schinese, then english.
func loadLocalization(path string, dst map[string]string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		raw = raw[3:]
	}
	r := csv.NewReader(bytes.NewReader(raw))
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil || len(rows) < 2 {
		return
	}
	keyCol, zhCol, enCol := 0, -1, -1
	for i, h := range rows[0] {
		switch strings.ToLower(strings.TrimSpace(h)) {
		case "key":
			keyCol = i
		case "schinese":
			zhCol = i
		case "english":
			enCol = i
		}
	}
	for _, row := range rows[1:] {
		if keyCol >= len(row) {
			continue
		}
		k := strings.TrimSpace(row[keyCol])
		if k == "" {
			continue
		}
		val := ""
		if zhCol >= 0 && zhCol < len(row) {
			val = strings.TrimSpace(row[zhCol])
		}
		if val == "" && enCol >= 0 && enCol < len(row) {
			val = strings.TrimSpace(row[enCol])
		}
		if val != "" {
			dst[k] = val
		}
	}
}

// BuildItemCatalog parses vanilla items.xml + Localization.txt, applies enabled mod XPath patches
// (<append>/<set>/<remove>), resolves Extends inheritance, and prefers loose PNG icons over atlases.
func BuildItemCatalog(serverDir, modsDir string) ([]CatalogItem, error) {
	baseXMLPath := filepath.Join(serverDir, "Data", "Config", "items.xml")
	raw, err := os.ReadFile(baseXMLPath)
	if err != nil {
		return nil, fmt.Errorf("read base items.xml: %w", err)
	}
	root, err := parseXMLTree(raw)
	if err != nil {
		return nil, fmt.Errorf("parse base items.xml: %w", err)
	}

	loc := map[string]string{}
	loadLocalizationDir(filepath.Join(serverDir, "Data", "Config"), loc)

	sources := map[string]string{}
	modIcons := map[string]bool{}
	vanillaIcons := scanLooseIcons(filepath.Join(serverDir, "Data", "ItemIcons"))

	// Enabled mods are applied in sorted folder order, matching 7dtd load order.
	modEntries, _ := os.ReadDir(modsDir)
	sort.Slice(modEntries, func(i, j int) bool {
		return strings.ToLower(modEntries[i].Name()) < strings.ToLower(modEntries[j].Name())
	})
	for _, me := range modEntries {
		if !me.IsDir() || strings.HasPrefix(me.Name(), ".install-") {
			continue
		}
		mDir := filepath.Join(modsDir, me.Name())
		loadLocalizationDir(filepath.Join(mDir, "Config"), loc)
		for k := range scanLooseIcons(filepath.Join(mDir, "ItemIcons")) {
			modIcons[k] = true
		}
		patchPath := filepath.Join(mDir, "Config", "items.xml")
		patchRaw, err := os.ReadFile(patchPath)
		if err != nil {
			continue
		}
		patchTree, err := parseXMLTree(patchRaw)
		if err != nil {
			continue
		}
		applyXPathPatch(root, patchTree, me.Name(), sources)
	}

	propsByItem := map[string]map[string]string{}
	var order []string
	for _, ch := range root.Children {
		if ch.Tag != "item" {
			continue
		}
		id, ok := ch.getAttr("name")
		if !ok || id == "" {
			continue
		}
		pm := map[string]string{}
		for _, prop := range ch.Children {
			if prop.Tag != "property" {
				continue
			}
			pn, ok := prop.getAttr("name")
			if !ok {
				continue
			}
			pv, _ := prop.getAttr("value")
			pm[pn] = pv
		}
		if _, exists := propsByItem[id]; !exists {
			order = append(order, id)
		}
		propsByItem[id] = pm
	}

	resolveProp := func(itemID, propName string) string {
		seen := map[string]bool{}
		cur := itemID
		for cur != "" && !seen[cur] {
			seen[cur] = true
			pm, ok := propsByItem[cur]
			if !ok {
				return ""
			}
			if v, ok := pm[propName]; ok && v != "" {
				return v
			}
			cur = pm["Extends"]
		}
		return ""
	}

	out := make([]CatalogItem, 0, len(order))
	for _, id := range order {
		display := loc[id]
		if display == "" {
			display = id
		}
		iconName := resolveProp(id, "CustomIcon")
		if iconName == "" {
			iconName = id
		}
		iconPath := ""
		key := strings.ToLower(iconName)
		switch {
		case modIcons[key]:
			iconPath = "loose:" + iconName + ".png"
		case vanillaIcons[key]:
			iconPath = "loose:" + iconName + ".png"
		default:
			iconPath = "atlas:" + iconName
		}
		src := sources[id]
		if src == "" {
			src = "vanilla"
		}
		out = append(out, CatalogItem{
			ItemID:      id,
			DisplayName: display,
			IconName:    iconName,
			IconPath:    iconPath,
			ModSource:   src,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].ItemID) < strings.ToLower(out[j].ItemID)
	})
	return out, nil
}

func scanLooseIcons(dir string) map[string]bool {
	out := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		out[strings.ToLower(stem)] = true
	}
	return out
}

// ResolveIconFile locates a loose PNG icon prioritizing enabled mods over vanilla Data/ItemIcons/.
func ResolveIconFile(serverDir, modsDir, filename string) (string, error) {
	if filename == "" || filepath.Base(filename) != filename || strings.ContainsAny(filename, `/\:`) || !strings.EqualFold(filepath.Ext(filename), ".png") {
		return "", fmt.Errorf("invalid icon filename %q", filename)
	}
	modEntries, _ := os.ReadDir(modsDir)
	sort.Slice(modEntries, func(i, j int) bool {
		return strings.ToLower(modEntries[i].Name()) > strings.ToLower(modEntries[j].Name())
	})
	for _, me := range modEntries {
		if !me.IsDir() {
			continue
		}
		cand := filepath.Join(modsDir, me.Name(), "ItemIcons", filename)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, nil
		}
	}
	vanilla := filepath.Join(serverDir, "Data", "ItemIcons", filename)
	if info, err := os.Stat(vanilla); err == nil && !info.IsDir() {
		return vanilla, nil
	}
	return "", os.ErrNotExist
}
