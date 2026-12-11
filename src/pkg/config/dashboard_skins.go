package config

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/hivecommons/hive/pkg/dashboard/skin"
)

// MaxDashboardSkins bounds how many skin documents one hive stores. Saved
// skins are small (text and tokens); the cap keeps hive.yaml readable and
// every config write bounded.
const MaxDashboardSkins = 64

// MaxDashboardSkinsTotalBytes bounds the whole saved collection, so the
// per-document 1 MiB limit cannot multiply into a 64 MiB hive.yaml.
const MaxDashboardSkinsTotalBytes = 2 << 20

// skinDeviceKeys are the per-device selection keys the dashboard may write.
// They match skin.FormFactorLayouts minus base, which means "every screen".
var skinDeviceKeys = []string{"phone", "tablet", "desktop", "wide", "tv"}

// DashboardSkinsConfig is the skins look layer (RFC #22969, issues #22993,
// #23000-#23003). It stores the skin documents people made, the hive-wide
// default selection, and the per-person and per-device choices. The zero
// value changes nothing: no documents, no selection, today's look.
//
// Selection is never a style string. It names a validated document; the
// spoke always re-renders CSS from the document server side, so a stored
// choice cannot smuggle CSS into a browser.
type DashboardSkinsConfig struct {
	// Selection is the hive default skin id. Empty means the built-in theme
	// (dashboard.theme plus theme_overrides) is the default look.
	Selection string `yaml:"selection,omitempty" json:"selection,omitempty"`
	// ViewerChoice lets a signed-in person keep their own selection. Nil
	// means on. False pins every viewer to Selection.
	ViewerChoice *bool `yaml:"viewer_choice,omitempty" json:"viewer_choice,omitempty"`
	// ByUser maps an identity key (the X-Hive-User value, or "local") to a
	// skin id. It is the per-person choice and wins over ByDevice.
	ByUser map[string]string `yaml:"by_user,omitempty" json:"by_user,omitempty"`
	// ByDevice maps a form factor to a skin id for people who have no
	// personal choice. It is the per-device fallback.
	ByDevice map[string]string `yaml:"by_device,omitempty" json:"by_device,omitempty"`
	// Documents are the saved skin documents. Each is validated by the skin
	// package on load and on every save.
	Documents []skin.Skin `yaml:"documents,omitempty" json:"documents,omitempty"`
}

// ViewerChoiceEnabled reports whether per-person selection is honored.
func (c DashboardSkinsConfig) ViewerChoiceEnabled() bool {
	return c.ViewerChoice == nil || *c.ViewerChoice
}

// Document returns the saved document with id, if any.
func (c *DashboardSkinsConfig) Document(id string) (*skin.Skin, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, false
	}
	for i := range c.Documents {
		if c.Documents[i].Metadata.ID == id {
			return &c.Documents[i], true
		}
	}
	return nil, false
}

// Resolve returns the skin id a person on a device should get and where the
// choice came from: person, device, hive or default. A selection that names
// no saved document is ignored, so a deleted or hand-edited id falls back
// instead of breaking the dashboard.
func (c DashboardSkinsConfig) Resolve(user, device string) (id, source string) {
	if !c.ViewerChoiceEnabled() {
		return c.existing(c.Selection, "hive")
	}
	if v := strings.TrimSpace(c.ByUser[strings.TrimSpace(user)]); v != "" {
		if id, source = c.existing(v, "person"); id != "" {
			return id, source
		}
	}
	if v := strings.TrimSpace(c.ByDevice[strings.TrimSpace(device)]); v != "" {
		if id, source = c.existing(v, "device"); id != "" {
			return id, source
		}
	}
	return c.existing(c.Selection, "hive")
}

func (c *DashboardSkinsConfig) existing(candidate, source string) (string, string) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return "", "default"
	}
	if !c.skinExists(candidate) {
		return "", "default"
	}
	return candidate, source
}

// skinExists reports whether id names a saved document or a built-in skin.
// Built-ins (hive/<theme>) are selectable but never editable in place; a
// person duplicates one to change it.
func (c *DashboardSkinsConfig) skinExists(id string) bool {
	if _, ok := c.Document(id); ok {
		return true
	}
	_, ok := skin.Builtin(id)
	return ok
}

// Validate refuses a skins block whose documents do not validate, whose ids
// repeat, or whose selections name a document that is not saved.
func (c *DashboardSkinsConfig) Validate() error {
	if len(c.Documents) > MaxDashboardSkins {
		return fmt.Errorf("dashboard.skins.documents has %d skins, more than the limit of %d", len(c.Documents), MaxDashboardSkins)
	}
	seen := map[string]bool{}
	total := 0
	for i := range c.Documents {
		doc := &c.Documents[i]
		if err := skin.Validate(doc); err != nil {
			return fmt.Errorf("dashboard.skins.documents[%d] (%s): %w", i, doc.Metadata.ID, err)
		}
		if strings.HasPrefix(doc.Metadata.ID, skin.BuiltinOwner+"/") {
			return fmt.Errorf("dashboard.skins.documents stores %s under the reserved %s/ owner", doc.Metadata.ID, skin.BuiltinOwner)
		}
		if seen[doc.Metadata.ID] {
			return fmt.Errorf("dashboard.skins.documents lists %s more than once", doc.Metadata.ID)
		}
		seen[doc.Metadata.ID] = true
		if canonical, err := skin.Canonical(doc); err == nil {
			total += len(canonical)
		}
	}
	if total > MaxDashboardSkinsTotalBytes {
		return fmt.Errorf("dashboard.skins.documents holds %d bytes, more than the limit of %d", total, MaxDashboardSkinsTotalBytes)
	}
	check := func(field, id string) error {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil
		}
		if !seen[id] {
			if _, builtin := skin.Builtin(id); !builtin {
				return fmt.Errorf("%s names the skin %q, which is neither saved nor built in", field, id)
			}
		}
		return nil
	}
	if err := check("dashboard.skins.selection", c.Selection); err != nil {
		return err
	}
	for _, user := range sortedSkinKeys(c.ByUser) {
		if err := check("dashboard.skins.by_user."+user, c.ByUser[user]); err != nil {
			return err
		}
	}
	for _, device := range sortedSkinKeys(c.ByDevice) {
		if !slices.Contains(skinDeviceKeys, device) {
			return fmt.Errorf("dashboard.skins.by_device names %q; use %s", device, strings.Join(skinDeviceKeys, ", "))
		}
		if err := check("dashboard.skins.by_device."+device, c.ByDevice[device]); err != nil {
			return err
		}
	}
	return nil
}

func sortedSkinKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// SetSelection records one selection and reports where it went. scope is
// "person" (the default), "device" or "hive". An empty skin id clears that
// selection. The caller persists the config.
func (c *DashboardSkinsConfig) SetSelection(scope, user, device, skinID string) error {
	skinID = strings.TrimSpace(skinID)
	if skinID != "" && !c.skinExists(skinID) {
		return fmt.Errorf("no saved or built-in skin has the id %q", skinID)
	}
	switch scope {
	case "", "person":
		user = strings.TrimSpace(user)
		if user == "" {
			return fmt.Errorf("a personal skin choice needs a signed-in user")
		}
		c.ByUser = setSkinMap(c.ByUser, user, skinID)
	case "device":
		device = strings.TrimSpace(device)
		if !slices.Contains(skinDeviceKeys, device) {
			return fmt.Errorf("a device skin choice names one of %s", strings.Join(skinDeviceKeys, ", "))
		}
		c.ByDevice = setSkinMap(c.ByDevice, device, skinID)
	case "hive":
		c.Selection = skinID
	default:
		return fmt.Errorf("skin selection scope %q is not person, device or hive", scope)
	}
	return nil
}

func setSkinMap(m map[string]string, key, value string) map[string]string {
	if value == "" {
		delete(m, key)
		if len(m) == 0 {
			return nil
		}
		return m
	}
	if m == nil {
		m = map[string]string{}
	}
	m[key] = value
	return m
}

// Upsert saves or replaces a document by id. The caller validates and
// persists; this only keeps the slice consistent.
func (c *DashboardSkinsConfig) Upsert(doc skin.Skin) {
	for i := range c.Documents {
		if c.Documents[i].Metadata.ID == doc.Metadata.ID {
			c.Documents[i] = doc
			return
		}
	}
	c.Documents = append(c.Documents, doc)
}

// Remove deletes a document and every selection that named it. It reports
// whether the document existed.
func (c *DashboardSkinsConfig) Remove(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	out := c.Documents[:0]
	found := false
	for _, doc := range c.Documents {
		if doc.Metadata.ID == id {
			found = true
			continue
		}
		out = append(out, doc)
	}
	if !found {
		return false
	}
	c.Documents = out
	if c.Selection == id {
		c.Selection = ""
	}
	for k, v := range c.ByUser {
		if v == id {
			delete(c.ByUser, k)
		}
	}
	for k, v := range c.ByDevice {
		if v == id {
			delete(c.ByDevice, k)
		}
	}
	if len(c.ByUser) == 0 {
		c.ByUser = nil
	}
	if len(c.ByDevice) == 0 {
		c.ByDevice = nil
	}
	return true
}
