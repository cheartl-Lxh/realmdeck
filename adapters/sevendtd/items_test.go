package sevendtd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuildItemCatalogXPathExtendsAndIcons(t *testing.T) {
	root := t.TempDir()
	srvDir := filepath.Join(root, "server")
	modsDir := filepath.Join(root, "mods")
	_ = os.MkdirAll(filepath.Join(srvDir, "Data", "Config"), 0o750)
	_ = os.MkdirAll(filepath.Join(srvDir, "Data", "ItemIcons"), 0o750)
	_ = os.MkdirAll(filepath.Join(modsDir, "Z_CustomMod", "Config"), 0o750)
	_ = os.MkdirAll(filepath.Join(modsDir, "Z_CustomMod", "ItemIcons"), 0o750)

	baseXML := `<items>
  <item name="gunBase">
    <property name="CustomIcon" value="baseIcon"/>
    <property name="Damage" value="10"/>
  </item>
  <item name="gunChild">
    <property name="Extends" value="gunBase"/>
  </item>
  <item name="removedItem"/>
</items>`
	_ = os.WriteFile(filepath.Join(srvDir, "Data", "Config", "items.xml"), []byte(baseXML), 0o640)
	_ = os.WriteFile(filepath.Join(srvDir, "Data", "Config", "Localization.txt"), []byte("\xef\xbb\xbfKey,english,schinese\ngunBase,Base Gun,基础手枪\ngunChild,Child Gun,\n"), 0o640)
	_ = os.WriteFile(filepath.Join(srvDir, "Data", "ItemIcons", "baseIcon.png"), []byte("vanilla-png"), 0o640)

	modPatch := `<configs>
  <append xpath="/items">
    <item name="modBlade">
      <property name="CustomIcon" value="bladeIcon"/>
    </item>
  </append>
  <set xpath="/items/item[@name='gunBase']/property[@name='Damage']/@value">99</set>
  <remove xpath="/items/item[@name='removedItem']"/>
</configs>`
	_ = os.WriteFile(filepath.Join(modsDir, "Z_CustomMod", "Config", "items.xml"), []byte(modPatch), 0o640)
	_ = os.WriteFile(filepath.Join(modsDir, "Z_CustomMod", "Config", "Localization.txt"), []byte("Key,english,schinese\nmodBlade,Mod Blade,模组光剑\n"), 0o640)
	_ = os.WriteFile(filepath.Join(modsDir, "Z_CustomMod", "ItemIcons", "bladeIcon.png"), []byte("mod-png"), 0o640)
	_ = os.WriteFile(filepath.Join(modsDir, "Z_CustomMod", "ItemIcons", "baseIcon.png"), []byte("override-png"), 0o640)

	catalog, err := BuildItemCatalog(srvDir, modsDir)
	if err != nil {
		t.Fatalf("BuildItemCatalog failed: %v", err)
	}
	if len(catalog) != 3 {
		t.Fatalf("expected 3 items (removedItem dropped), got %+v", catalog)
	}
	byID := map[string]CatalogItem{}
	for _, it := range catalog {
		byID[it.ItemID] = it
	}
	if byID["gunBase"].DisplayName != "基础手枪" || byID["gunBase"].ModSource != "Z_CustomMod" {
		t.Fatalf("gunBase mismatch: %+v", byID["gunBase"])
	}
	if byID["gunChild"].DisplayName != "Child Gun" || byID["gunChild"].IconPath != "loose:baseIcon.png" {
		t.Fatalf("gunChild extends/localization mismatch: %+v", byID["gunChild"])
	}
	if byID["modBlade"].DisplayName != "模组光剑" || byID["modBlade"].IconPath != "loose:bladeIcon.png" {
		t.Fatalf("modBlade mismatch: %+v", byID["modBlade"])
	}

	// Mod loose icon must take priority over vanilla.
	p, err := ResolveIconFile(srvDir, modsDir, "baseIcon.png")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "override-png" {
		t.Fatalf("expected mod icon override, got %q", string(b))
	}
	if _, err := ResolveIconFile(srvDir, modsDir, "../secret.png"); err == nil {
		t.Fatal("expected path traversal rejection on icon lookup")
	}
}
