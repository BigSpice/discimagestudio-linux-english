package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	ov "github.com/oneo-me/onevra/source/components"
)

func (a *App) pageExport(c *ui.Context) {
	job, _, _, _ := a.jobState()
	a.smoothScroll(c, 3).FillHeight().Children(func() {
		centerWrap(c, 960, 12, func() {
			sectionCard(c, "Geometry", func() {
				ui.Row(c).Gap(8).Children(func() {
					ov.Text(c, "Preset").Width(72).FontSize(13).TextColor(colMuted)
					presets := a.allPresets()
					names := make([]string, len(presets))
					for i, g := range presets {
						names[i] = g.Name
					}
					if ovSelect(c, &a.geoName, "Geometry preset", names, 0) {
						for _, g := range presets {
							if g.Name == a.geoName {
								a.geo = g
								a.geoTotalF = float64(g.TotalSectors)
							}
						}
					}
				})
				ui.Row(c).AlignItems(ui.Start).Gap(16).Children(func() {
					ui.Column(c).Grow(1).Gap(10).Children(func() {
						fieldNum(c, "Total sectors", &a.geoTotalF, 16, 4600000, 16)
						fieldNum(c, "Inner radius mm", &a.geo.InnerMM, 20, 40, 0.001)
						fieldNum(c, "Outer radius mm", &a.geo.OuterMM, 40, 59, 0.001)
						fieldNum(c, "pitch linear", &a.geo.PitchLinear, -0.01, 0.01, 0.000001)
					})
					ui.Column(c).Grow(1).Gap(10).Children(func() {
						fieldNum(c, "pitch quadratic", &a.geo.PitchQuad, -0.01, 0.01, 0.000001)
						fieldNum(c, "pitch cubic", &a.geo.PitchCubic, -0.01, 0.01, 0.000001)
						fieldNum(c, "Fill sectors", &a.fillF, 0, 4600000, 16)
					})
				})
				ov.Text(c, "Fill sectors 0 = same as total sectors (whole disc).").FontSize(11).TextColor(colMuted)
			})
			sectionCard(c, "Tone and mode", func() {
				fieldSlider(c, "Dither", &a.proj.Dither, 0, 1, 0.01)
				fieldSlider(c, "Brightness", &a.proj.Brightness, -64, 64, 1)
				fieldNum(c, "Constraint step", &a.proj.ConstraintStep, 1, 512, 1)
				ui.Row(c).Gap(16).Children(func() {
					ov.Checkbox(c, &a.proj.FastOutput, "Fast output")
					ov.Checkbox(c, &a.proj.ReadCompat, "Read compatible")
					ov.Checkbox(c, &a.proj.SRGBLinear, "sRGB linearization")
				})
			})
			sectionCard(c, "Output", func() {
				fieldText(c, "ISO file", &a.proj.ISOPath)
				ui.Row(c).Gap(8).Children(func() {
					b := ov.Button(c, "Generate ISO", ov.ButtonPrimary)
					if job != "" || len(a.proj.Layers) == 0 {
						b.Disabled(true)
					}
					if b.Clicked() {
						go a.exportPipeline()
					}
					if len(a.proj.Layers) == 0 {
						ov.Text(c, "Add layers on the design page first").FontSize(12).TextColor(colMuted)
					}
				})
				a.progressRow(c, "solve")
			})
			sectionCard(c, "Readback preview", func() {
				_, isoErr := os.Stat(a.proj.ISOPath)
				ui.Row(c).Gap(10).Children(func() {
					b := ov.Button(c, "Generate readback preview", ov.ButtonPrimary)
					if job != "" || isoErr != nil {
						b.Disabled(true)
					}
					if b.Clicked() {
						go a.runSimulate()
					}
					ov.Text(c, "Run official simulate on current ISO, render disc readback effect").FontSize(12).TextColor(colMuted)
				})
				a.progressRow(c, "simulate")
				if a.simBmp != nil {
					ui.Row(c).Children(func() {
						ui.Box(c).Grow(1)
						ui.Box(c).Width(620).Height(620).
							Background(colPanel2).Radius(16).Border(1, colBorder).Children(func() {
							ui.Image(c, a.simBmp).Fill().Fit(ui.Contain)
						})
						ui.Box(c).Grow(1)
					})
					if a.simNote != "" {
						ov.Text(c, a.simNote).FontSize(12).TextColor(colMuted)
					}
				} else if isoErr != nil {
					ov.Text(c, "Generate ISO above first, then generate readback preview.").FontSize(12).TextColor(colMuted)
				} else {
					ov.Text(c, "No preview yet. After generating ISO, click 'Generate readback preview' to see disc effect.").FontSize(12).TextColor(colMuted)
				}
			})
			a.logCard(c, 12)
			ui.Row(c).Children(func() {
				ui.Box(c).Grow(1)
				b := ov.Button(c, "Next: Go to burning →", ov.ButtonPrimary)
				if _, err := os.Stat(a.proj.ISOPath); err != nil {
					b.Disabled(true)
				}
				if b.Clicked() {
					a.page = 4
				}
			})
		})
	})
}

// exportPipeline composes the canvas at full size and runs the official
// solver on it.
func (a *App) exportPipeline() {
	if err := ensureWorkDir(a.set.WorkDir); err != nil {
		a.logf("Failed to create work directory: %v", err)
		return
	}
	if dir := filepath.Dir(a.proj.ISOPath); dir != "" {
		_ = ensureWorkDir(dir)
	}
	a.syncMirrors()
	a.logf("Compositing canvas %dx%d (preprocessing %v)…", CanvasPx, CanvasPx, a.proj.Preproc)
	canvas := ComposeCanvas(&a.proj)
	canvasPath := filepath.Join(a.set.WorkDir, "canvas.png")
	if err := SavePNG(canvasPath, canvas); err != nil {
		a.logf("Failed to save canvas: %v", err)
		return
	}
	a.runSolve(canvasPath)
}

func (a *App) pageBurn(c *ui.Context) {
	job, _, _, _ := a.jobState()
	mi := a.mediaInfo()
	centerWrap(c, 860, 12, func() {
		ui.Row(c).Children(func() {
			if ov.Button(c, "← Back to export", ov.ButtonGhost).Clicked() {
				a.page = 3
			}
		})
		sectionCard(c, "Drive", func() {
			ov.Text(c, fmt.Sprintf("Device %s", a.set.Device)).FontSize(13).TextColor(colText)
			status := mi.Status
			if mi.Loaded && mi.Media != "" {
				status += " · " + mi.Media
			}
			ov.Text(c, "Disc status: "+status).FontSize(13).TextColor(colText)
			if mi.Blank {
				ov.Text(c, "Blank disc ready").FontSize(12).TextColor(colOK)
			}
			if ov.Button(c, "Refresh status", ov.ButtonSecondary).Clicked() {
				go a.refreshMedia()
			}
		})
		sectionCard(c, "Burning", func() {
			fieldText(c, "ISO file", &a.proj.ISOPath)
			if st, err := os.Stat(a.proj.ISOPath); err == nil {
				ov.Text(c, fmt.Sprintf("Size %.0f MiB", float64(st.Size())/1048576)).
					FontSize(12).TextColor(colMuted)
			} else {
				ov.Text(c, "ISO does not exist, generate it on the export page first").FontSize(12).TextColor(colDanger)
			}
			ui.Row(c).Gap(8).Children(func() {
				ov.Text(c, "Speed").Width(52).FontSize(13).TextColor(colMuted)
				ovSelect(c, &a.speedSel, "Burn speed", []string{"4", "8", "12", "16"}, 120)
				ov.Text(c, "× (definitive is 8×)").FontSize(12).TextColor(colMuted)
			})
			ui.Row(c).Gap(8).Children(func() {
				b := ov.Button(c, "Start burning", ov.ButtonSecondary)
				if job != "" || !mi.Blank {
					b.Disabled(true)
				}
				if b.Clicked() {
					go a.confirmAndBurn()
				}
				if ov.Button(c, "Eject", ov.ButtonSecondary).Clicked() {
					go func() {
						_ = runEject(a.set.Device)
						a.refreshMedia()
					}()
				}
			})
			a.progressRow(c, "burn")
		})
		a.logCard(c, 12)
	})
}

func runEject(device string) error {
	return exec.Command("eject", device).Run()
}

func (a *App) confirmAndBurn() {
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:    mygo.MessageWarning,
		Message: "Burn ISO to the current disc?",
		Detail:  a.proj.ISOPath,
		Buttons: []string{"Cancel", "Burn"},
	})
	if err != nil || res.Button != 1 {
		return
	}
	a.syncMirrors()
	a.set.save()
	a.runBurn()
}