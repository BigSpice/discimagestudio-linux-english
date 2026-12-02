package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	ov "github.com/oneo-me/onevra/source/components"
)

// The calibration page drives bczhc's disc-probe (python -m discprobe)
// the same way the other pages drive the official CLI: timing measures
// the spindle behaviour, geo fits the spiral geometry of a burned disc,
// disexport turns a geo result into a solver preset. All measurement
// math stays inside disc-probe; this file only runs it and parses its
// summary.json outputs.

// ---- result types & parsers (pure, unit-tested against real fixtures)

type TimingZone struct {
	Fraction  float64
	RadiusMM  float64
	RPM       float64
	JitterDeg float64
	Coherence float64
}

type TimingResult struct {
	Dir   string
	Drive string
	Disc  string
	Mode  string // rotation mode from the phase probe: CAV, CLV, ...
	Zones []TimingZone
}

type timingJSON struct {
	Identity struct {
		Drive string `json:"drive"`
		Disc  string `json:"disc"`
	} `json:"identity"`
	Period struct {
		Zones []struct {
			Fraction  float64 `json:"fraction"`
			RadiusMM  float64 `json:"nominal_radius_mm"`
			RPM       float64 `json:"rpm"`
			JitterDeg float64 `json:"jitter_deg"`
			Coherence float64 `json:"coherence"`
		} `json:"zones"`
	} `json:"period"`
	Phase struct {
		Mode string `json:"rotation_mode"`
	} `json:"phase"`
}

func parseTimingSummary(b []byte) (*TimingResult, error) {
	var j timingJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, err
	}
	r := &TimingResult{Drive: j.Identity.Drive, Disc: j.Identity.Disc, Mode: j.Phase.Mode}
	for _, z := range j.Period.Zones {
		r.Zones = append(r.Zones, TimingZone{z.Fraction, z.RadiusMM, z.RPM, z.JitterDeg, z.Coherence})
	}
	if len(r.Zones) == 0 {
		return nil, fmt.Errorf("timing summary has no zones")
	}
	return r, nil
}

type GeoResult struct {
	Dir      string
	R0MM     float64
	PitchUm  float64
	BitNm    float64
	RMSDeg   float64
	Chi2     float64
	SigmaDeg float64
	SpanMM   [2]float64
}

type geoJSON struct {
	Fit struct {
		R0     float64   `json:"r0_mm_at_bit"`
		Pitch  float64   `json:"pitch_um_at_bit"`
		Bit    float64   `json:"bit_nm_assumed"`
		RMS    float64   `json:"residual_rms_deg"`
		Chi2   float64   `json:"chi2_per_dof"`
		Sigma  float64   `json:"angle_sigma_measured_span_deg"`
		SpanMM []float64 `json:"measured_span_mm"`
	} `json:"fit"`
}

func parseGeoSummary(b []byte) (*GeoResult, error) {
	var j geoJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, err
	}
	r := &GeoResult{
		R0MM: j.Fit.R0, PitchUm: j.Fit.Pitch, BitNm: j.Fit.Bit,
		RMSDeg: j.Fit.RMS, Chi2: j.Fit.Chi2, SigmaDeg: j.Fit.Sigma,
	}
	if len(j.Fit.SpanMM) == 2 {
		r.SpanMM = [2]float64{j.Fit.SpanMM[0], j.Fit.SpanMM[1]}
	}
	if r.R0MM == 0 {
		return nil, fmt.Errorf("geo summary has no fit result (measurement may have stopped midway)")
	}
	return r, nil
}

type presetJSON struct {
	Preset struct {
		Name         string  `json:"displayName"`
		TotalSectors int     `json:"totalSectors"`
		InnerMM      float64 `json:"innerRadiusMm"`
		OuterMM      float64 `json:"outerRadiusMm"`
		ChannelBitNm float64 `json:"channelBitLengthNm"`
		PitchLinear  float64 `json:"pitchLinear"`
		PitchQuad    float64 `json:"pitchQuadratic"`
		PitchCubic   float64 `json:"pitchCubic"`
	} `json:"preset"`
}

func parsePresetFile(b []byte) (GeoPreset, error) {
	var j presetJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return GeoPreset{}, err
	}
	p := j.Preset
	if p.TotalSectors == 0 || p.InnerMM == 0 {
		return GeoPreset{}, fmt.Errorf("preset file incomplete")
	}
	return GeoPreset{
		Name: p.Name, TotalSectors: p.TotalSectors,
		InnerMM: p.InnerMM, OuterMM: p.OuterMM,
		PitchLinear: p.PitchLinear, PitchQuad: p.PitchQuad, PitchCubic: p.PitchCubic,
		ChannelBitNm: p.ChannelBitNm,
	}, nil
}

// geoVerdict grades a geo fit by disc-probe's own published thresholds:
// angle uncertainty ≤0.25° is clean, ≤0.6° usable but noisy, above that
// too noisy; χ²/dof above 2 means systematic deviation the cubic export
// fit is expected to absorb.
func geoVerdict(g *GeoResult) string {
	var s string
	switch {
	case g.SigmaDeg <= 0.25:
		s = "Measurement precision meets standard, usable"
	case g.SigmaDeg <= 0.6:
		s = "Usable, but noisy"
	default:
		s = "Too noisy, suggest changing speed or disc and re-measuring"
	}
	if g.Chi2 > 2 {
		s += " · χ²/dof high (systematic deviation absorbed by cubic export fit)"
	}
	return s
}

// ---- result directory scanning

func resultDirs(probeDir, prefix string) []string {
	ents, err := os.ReadDir(filepath.Join(probeDir, "results"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			out = append(out, filepath.Join(probeDir, "results", e.Name()))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		fi, _ := os.Stat(out[i])
		fj, _ := os.Stat(out[j])
		return fi.ModTime().Before(fj.ModTime())
	})
	return out
}

func newestResultDir(probeDir, prefix string, exclude map[string]bool) string {
	dirs := resultDirs(probeDir, prefix)
	for i := len(dirs) - 1; i >= 0; i-- {
		if exclude == nil || !exclude[dirs[i]] {
			return dirs[i]
		}
	}
	return ""
}

func snapshotDirs(probeDir, prefix string) map[string]bool {
	m := map[string]bool{}
	for _, d := range resultDirs(probeDir, prefix) {
		m[d] = true
	}
	return m
}

func loadTimingFrom(dir string) (*TimingResult, error) {
	b, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		return nil, err
	}
	r, err := parseTimingSummary(b)
	if err != nil {
		return nil, err
	}
	r.Dir = dir
	return r, nil
}

func loadGeoFrom(dir string) (*GeoResult, error) {
	b, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		return nil, err
	}
	r, err := parseGeoSummary(b)
	if err != nil {
		return nil, err
	}
	r.Dir = dir
	return r, nil
}

// loadLatestCalib parses the newest timing/geo results disc-probe has on
// disk, so the page opens showing the last measurement instead of blanks.
func (a *App) loadLatestCalib() {
	if t := newestResultDir(a.set.ProbeDir, "timing-", nil); t != "" {
		if r, err := loadTimingFrom(t); err == nil {
			a.calibTiming = r
		}
	}
	if g := newestResultDir(a.set.ProbeDir, "geo-", nil); g != "" {
		if r, err := loadGeoFrom(g); err == nil {
			a.calibGeo = r
		}
	}
	a.poke()
}

// ---- jobs

func (a *App) probeCmd(args ...string) (string, []string) {
	full := append([]string{"-m", "discprobe"}, args...)
	return a.set.Python, full
}

func (a *App) runTiming() {
	a.setJob("timing")
	before := snapshotDirs(a.set.ProbeDir, "timing-")
	name, args := a.probeCmd("timing", "--drive", a.set.Device)
	a.logf("$ (cd %s) %s %s", a.set.ProbeDir, name, strings.Join(args, " "))
	err := runStreamingDir(context.Background(), a.set.ProbeDir, name, args,
		func(l string) { a.logf("%s", l) }, nil)
	if err == nil {
		dir := newestResultDir(a.set.ProbeDir, "timing-", before)
		if dir == "" {
			err = fmt.Errorf("timing finished but no new result directory found")
		} else if r, perr := loadTimingFrom(dir); perr != nil {
			err = perr
		} else {
			a.calibTiming = r
			a.logf("timing done: %s, rotation mode %s", filepath.Base(dir), r.Mode)
		}
	}
	if err != nil {
		a.logf("timing failed: %v", err)
	}
	a.endJob(err)
}

func (a *App) runGeo() {
	a.setJob("geo")
	before := snapshotDirs(a.set.ProbeDir, "geo-")
	name, args := a.probeCmd("geo", "--drive", a.set.Device,
		"--speed", a.calibSpeed, "--sectors", "16")
	a.logf("$ (cd %s) %s %s", a.set.ProbeDir, name, strings.Join(args, " "))
	err := runStreamingDir(context.Background(), a.set.ProbeDir, name, args,
		func(l string) { a.logf("%s", l) }, nil)
	if err == nil {
		dir := newestResultDir(a.set.ProbeDir, "geo-", before)
		if dir == "" {
			err = fmt.Errorf("geo finished but no new result directory found")
		} else if r, perr := loadGeoFrom(dir); perr != nil {
			err = perr
		} else {
			a.calibGeo = r
			a.logf("geo done: r0 %.5f mm, pitch %.6f µm, %s", r.R0MM, r.PitchUm, geoVerdict(r))
		}
	}
	if err != nil {
		a.logf("geo failed: %v", err)
	}
	a.endJob(err)
}

func (a *App) runDisexport() {
	if a.calibGeo == nil {
		return
	}
	a.setJob("disexport")
	sectors := int(a.calibSectorsF)
	out := filepath.Join(a.set.WorkDir, "calib-preset.json")
	_ = ensureWorkDir(a.set.WorkDir)
	name, args := a.probeCmd("disexport", "--geo", a.calibGeo.Dir,
		"--sectors", itoa(sectors), "--output", out)
	a.logf("$ (cd %s) %s %s", a.set.ProbeDir, name, strings.Join(args, " "))
	err := runStreamingDir(context.Background(), a.set.ProbeDir, name, args,
		func(l string) { a.logf("%s", l) }, nil)
	if err == nil {
		b, rerr := os.ReadFile(out)
		if rerr != nil {
			err = rerr
		} else if g, perr := parsePresetFile(b); perr != nil {
			err = perr
		} else {
			if strings.TrimSpace(a.calibPresetName) != "" {
				g.Name = a.calibPresetName
			}
			a.set.CustomPresets = append(a.set.CustomPresets, g)
			a.set.save()
			a.logf("preset saved: %s (total sectors %d, inner radius %.4f, outer radius %.4f)",
				g.Name, g.TotalSectors, g.InnerMM, g.OuterMM)
		}
	}
	if err != nil {
		a.logf("export preset failed: %v", err)
	}
	a.endJob(err)
}

// ---- page

func (a *App) pageCalib(c *ui.Context) {
	job, _, _, _ := a.jobState()
	busy := job != ""
	a.smoothScroll(c, 2).FillHeight().Children(func() {
		centerWrap(c, 860, 12, func() {
			sectionCard(c, "Calibration backend · disc-probe", func() {
				ov.Text(c, fmt.Sprintf("Dir %s · Device %s", a.set.ProbeDir, a.set.Device)).
					FontSize(13).TextColor(colText)
				ov.Text(c, "timing/geo read the phase of data already burned on the disc: the drive must have a burned disc. geo takes a few minutes.").
					FontSize(12).TextColor(colMuted)
				if ov.Button(c, "Load latest result", ov.ButtonSecondary).Clicked() {
					go a.loadLatestCalib()
				}
			})
			sectionCard(c, "Speed measurement · timing", func() {
				ui.Row(c).Gap(8).Children(func() {
					b := ov.Button(c, "Run speed measurement", ov.ButtonPrimary)
					if busy {
						b.Disabled(true)
					}
					if b.Clicked() {
						go a.runTiming()
					}
					ov.Text(c, "Measure RPM and jitter in three radius zones, determine CAV/CLV").FontSize(12).TextColor(colMuted)
				})
				a.progressRow(c, "timing")
				if t := a.calibTiming; t != nil {
					ov.Text(c, fmt.Sprintf("Drive %s · Disc %s · Rotation mode %s", t.Drive, t.Disc, t.Mode)).
						FontSize(13).TextColor(colText)
					for _, z := range t.Zones {
						ov.Text(c, fmt.Sprintf("r %.1f mm · %.1f rpm · jitter %.2f° · coherence %.3f",
							z.RadiusMM, z.RPM, z.JitterDeg, z.Coherence)).
							FontSize(12).TextColor(colMuted)
					}
				} else {
					ov.Text(c, "No speed result yet.").FontSize(12).TextColor(colMuted)
				}
			})
			sectionCard(c, "Geometry fit · geo", func() {
				ui.Row(c).Gap(8).Children(func() {
					ov.Text(c, "Speed").Width(40).FontSize(13).TextColor(colMuted)
					ovSelect(c, &a.calibSpeed, "geo speed", []string{"2.4x", "4x", "8x"}, 110)
					b := ov.Button(c, "Run geometry fit", ov.ButtonPrimary)
					if busy {
						b.Disabled(true)
					}
					if b.Clicked() {
						go a.runGeo()
					}
					ov.Text(c, "Step-read phase fitting spiral geometry (16 sectors/read)").FontSize(12).TextColor(colMuted)
				})
				a.progressRow(c, "geo")
				if g := a.calibGeo; g != nil {
					ov.Text(c, fmt.Sprintf("r0 %.5f mm · pitch %.6f µm · bit %.1f nm · measured span %.1f–%.1f mm",
						g.R0MM, g.PitchUm, g.BitNm, g.SpanMM[0], g.SpanMM[1])).
						FontSize(13).TextColor(colText)
					ov.Text(c, fmt.Sprintf("residual RMS %.3f° · χ²/dof %.2f · angle uncertainty %.3f°",
						g.RMSDeg, g.Chi2, g.SigmaDeg)).FontSize(12).TextColor(colMuted)
					ov.Text(c, geoVerdict(g)).FontSize(12).TextColor(colOK)
				} else {
					ov.Text(c, "No geometry result yet.").FontSize(12).TextColor(colMuted)
				}
			})
			sectionCard(c, "Export as solver preset · disexport", func() {
				fieldNum(c, "Total sectors", &a.calibSectorsF, 16, 4600000, 16)
				ov.Text(c, "Total sectors: fill the disc capacity (the blank disc info number), consistent with the export page solver.").
					FontSize(11).TextColor(colMuted)
				fieldText(c, "Preset name", &a.calibPresetName)
				ui.Row(c).Gap(8).Children(func() {
					b := ov.Button(c, "Export and save as preset", ov.ButtonPrimary)
					if busy || a.calibGeo == nil {
						b.Disabled(true)
					}
					if b.Clicked() {
						go a.runDisexport()
					}
					if a.calibGeo == nil {
						ov.Text(c, "Run a geometry fit first (or load the latest result)").FontSize(12).TextColor(colMuted)
					} else {
						ov.Text(c, "After saving, select it in the export page's preset list").FontSize(12).TextColor(colMuted)
					}
				})
				a.progressRow(c, "disexport")
			})
			a.logCard(c, 12)
		})
	})
}