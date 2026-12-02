package main

import (
	"fmt"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	ov "github.com/oneo-me/onevra/source/components"
)

func (a *App) pageHome(c *ui.Context) {
	centerWrap(c, 1120, 16, func() {
		ov.Text(c, "Burn images into DVD data surface").FontSize(24).Bold().TextColor(colText)
		ov.Text(c, "Design composition → Generate ISO → Readback preview → Burn to disc. All disc mathematics done by official CLI; this app only handles interaction and scheduling.").
			FontSize(13).TextColor(colMuted)
		// Pipeline status: where the current project stands, with the
		// jump to whichever step is next.
		mi := a.mediaInfo()
		ui.Row(c).Gap(12).Children(func() {
			layerStatus, layerOK := "No layers yet", false
			if len(a.proj.Layers) > 0 {
				layerStatus, layerOK = fmt.Sprintf("%d layers", len(a.proj.Layers)), true
			}
			a.statusCard(c, "① Design composition", layerStatus, layerOK, "Go to design", 1)
			isoStatus, isoOK := "Not yet generated", false
			if st, err := os.Stat(a.proj.ISOPath); err == nil {
				isoStatus, isoOK = fmt.Sprintf("Generated · %.0f MiB", float64(st.Size())/1048576), true
			}
			a.statusCard(c, "② Generate ISO", isoStatus, isoOK, "Go to export", 3)
			discStatus, discOK := "No disc detected", false
			if mi.Loaded {
				discStatus = mi.Status
				if mi.Blank {
					discStatus, discOK = "Blank disc ready", true
				}
			}
			a.statusCard(c, "③ Burning", discStatus, discOK, "Go to burn", 4)
			if a.cliWarn != "" {
				a.statusCard(c, "CLI version", a.cliWarn, false, "Go to settings", 5)
			}
		})
		// Geometry preset tiles, the local counterpart of the official
		// GUI's home template tiles: one click applies the preset and
		// lands on the design page.
		sectionCard(c, "Geometry presets", func() {
			ov.Text(c, "Click to apply this geometry and enter design page; presets exported from calibration also appear here.").
				FontSize(12).TextColor(colMuted)
			for _, g := range a.allPresets() {
				preset := g
				ui.Row(c).Gap(8).Children(func() {
					ov.Text(c, preset.Name).Grow(1).FontSize(13).TextColor(colText)
					ov.Text(c, fmt.Sprintf("%d sectors · inner %.3f · outer %.3f mm",
						preset.TotalSectors, preset.InnerMM, preset.OuterMM)).
						FontSize(12).TextColor(colMuted)
					label, variant := "Apply", ov.ButtonSecondary
					if preset.Name == a.geo.Name {
						label, variant = "In use", ov.ButtonGhost
					}
					if ov.Button(c, label, variant).Clicked() {
						a.geo = preset
						a.geoTotalF = float64(preset.TotalSectors)
						a.geoName = preset.Name
						a.fillF = float64(a.proj.FillSectors)
						a.page = 1
					}
				})
			}
		})
		sectionCard(c, "Current parameters", func() {
			ov.Text(c, fmt.Sprintf("Geometry preset: %s (total sectors %d, inner radius %.4f mm, outer radius %.4f mm)",
				a.geo.Name, a.geo.TotalSectors, a.geo.InnerMM, a.geo.OuterMM)).FontSize(13).TextColor(colText)
			ov.Text(c, fmt.Sprintf("Tone: dither %.2f · brightness %.0f · fast output %v · read compat %v · constraint step %.0f",
				a.proj.Dither, a.proj.Brightness, a.proj.FastOutput, a.proj.ReadCompat, a.proj.ConstraintStep)).
				FontSize(13).TextColor(colText)
			ov.Text(c, fmt.Sprintf("%d layers · ISO output: %s", len(a.proj.Layers), a.proj.ISOPath)).
				FontSize(13).TextColor(colMuted)
		})
		a.logCard(c, 6)
	})
}

// statusCard is one pipeline-step card on the home page: the step's
// name, its live status, and the button that jumps to it.
func (a *App) statusCard(c *ui.Context, title, status string, ok bool, btnLabel string, page int) {
	ui.Column(c).Grow(1).Background(colPanel).Radius(12).Border(1, colBorder).
		Padding(14).Gap(8).Children(func() {
		ov.Text(c, title).FontSize(14).Bold().TextColor(colText)
		col := colMuted
		if ok {
			col = colOK
		}
		ov.Text(c, status).FontSize(12).TextColor(col)
		if ov.Button(c, btnLabel, ov.ButtonSecondary).Clicked() {
			a.page = page
		}
	})
}

// loadSimBitmap reads the simulate PNG into a display bitmap.
func (a *App) loadSimBitmap() {
	b, err := os.ReadFile(a.proj.SimPath)
	if err != nil {
		a.logf("Failed to read preview image: %v", err)
		return
	}
	bmp, err := ui.DecodeBitmap(b)
	if err != nil {
		a.logf("Failed to decode preview image: %v", err)
		return
	}
	a.simBmp = bmp
	a.simNote = "Preview image: " + a.proj.SimPath
}

func (a *App) pageSettings(c *ui.Context) {
	a.smoothScroll(c, 5).FillHeight().Children(func() {
		centerWrap(c, 720, 12, func() {
			sectionCard(c, "Backend", func() {
				fieldText(c, "Official CLI", &a.set.CLIPath)
				ui.Row(c).Gap(8).Children(func() {
					if ov.Button(c, "Browse…", ov.ButtonSecondary).Clicked() {
						go a.dialogPickCLI()
					}
					if ov.Button(c, "Run self-test", ov.ButtonSecondary).Clicked() {
						go a.runSelftest()
					}
				})
				a.progressRow(c, "selftest")
			})
			sectionCard(c, "Paths and devices", func() {
				fieldText(c, "Work directory", &a.set.WorkDir)
				fieldText(c, "Burn device", &a.set.Device)
				fieldNum(c, "Default speed", &a.burnSpeedF, 1, 48, 1)
			})
			sectionCard(c, "Calibration backend", func() {
				fieldText(c, "disc-probe", &a.set.ProbeDir)
				fieldText(c, "Python", &a.set.Python)
			})
			sectionCard(c, "About", func() {
				ov.Text(c, "Disc Image Studio · Linux GUI frontend").FontSize(13).TextColor(colText)
				ov.Text(c, "MyGo (native Go UI) shell + official disc-image-studio CLI backend; local version, offline.").
					FontSize(12).TextColor(colMuted)
				if ov.Button(c, "Save settings", ov.ButtonSecondary).Clicked() {
					a.set.BurnSpeed = int(a.burnSpeedF)
					a.set.save()
					a.logf("Settings saved")
				}
			})
			a.logCard(c, 8)
		})
	})
}

func (a *App) dialogPickCLI() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "Select disc-image-studio executable"})
	if err != nil || len(paths) == 0 {
		return
	}
	a.set.CLIPath = paths[0]
	a.set.save()
	a.logf("CLI path: %s", paths[0])
}

// fieldText renders a labelled text input row.
func fieldText(c *ui.Context, label string, v *string) {
	ui.Row(c).Gap(8).Children(func() {
		ov.Text(c, label).Width(72).FontSize(13).TextColor(colMuted)
		ov.TextBox(c, v, ov.TextBoxOptions{}).Label(label).Grow(1)
	})
}