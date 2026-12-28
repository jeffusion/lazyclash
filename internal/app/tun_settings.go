package app

import (
	"context"
	"reflect"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/store"
)

// TUNEditor contains only the ten editable fields and their lower-layer
// values. In particular native runtime defaults are never copied to Settings.
type TUNEditor struct {
	Generation string
	Settings   mihomo.TUNSettings
	Inherited  map[string]TUNField
}

type TUNField struct {
	Text   string
	Source mihomo.EditSource
}

func (a *App) GetTUNSettings(ctx context.Context) (TUNEditor, error) {
	unlock, err := store.ReadLock(ctx, a.Home)
	if err != nil {
		return TUNEditor{}, err
	}
	defer unlock()
	m, base, err := a.readCurrent(ctx)
	if err != nil {
		return TUNEditor{}, err
	}
	if m.Build == nil {
		return TUNEditor{}, missingPinnedRecipe()
	}
	editor := TUNEditor{Generation: base.target, Settings: m.TUNSettings, Inherited: make(map[string]TUNField)}
	// Render the lower layers independently, even if a pin is the only
	// thing making a given combination usable while TUN is on.
	m.TUNSettings = mihomo.TUNSettings{}
	m.TUN = false
	_, _, view, err := a.buildRecipeView(ctx, *m.Build, m, true)
	if err != nil {
		return TUNEditor{}, err
	}
	for _, key := range mihomo.TUNSettingKeys() {
		source := view.Ownership["tun."+key].Effective
		editor.Inherited[key] = TUNField{mihomo.TUNFieldText(view.TUNFields[key]), source}
	}
	return editor, nil
}

func (e TUNEditor) Field(key string) TUNField {
	if v, ok := e.Settings.Fields()[key]; ok {
		return TUNField{mihomo.TUNFieldText(v), mihomo.EditSourceSettings}
	}
	return e.Inherited[key]
}

func (e TUNEditor) AutoRoute() bool { return e.Field("auto-route").Text != "false" }

// SaveTUNSettings re-renders the same pinned subscription as the preview.
// It has no authority to change the switch, acquire a grant or start a core.
func (a *App) SaveTUNSettings(ctx context.Context, generation string, settings mihomo.TUNSettings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	return a.locked(ctx, func() error {
		m, base, err := a.loadCurrent()
		if err != nil {
			return err
		}
		if generation != base.target {
			return generationChanged()
		}
		if reflect.DeepEqual(m.TUNSettings, settings) {
			return nil
		}
		m.TUNSettings = settings
		built, err := a.buildAppliedRecipe(ctx, m)
		if err != nil {
			return err
		}
		native, err := mihomo.ReadTUNConfig(built.config)
		if err != nil {
			return err
		}
		if !native.AutoRoute && native.AutoRedirect {
			return diag.New("diagnostic.tun.redirect", "Automatic redirection requires automatic routing.")
		}
		m.EditNotices = built.notices
		candidate, err := a.checkCoreChange(ctx, m, built.config)
		if err != nil {
			return err
		}
		defer candidate.Close()
		return a.publishProfileRefreshUpdate(ctx, base.target, m, built.config, candidate, generationUpdate{apply: controller.Client.Reload, reloadGeo: true})
	})
}
