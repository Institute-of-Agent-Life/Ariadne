package layout

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Display describes one screen in device-independent points. The origin of
// the primary screen is [0, 0]. Screen ids are left out because they can
// change when a screen is plugged in again.
type Display struct {
	Size     [2]int  `json:"size"`
	WorkArea [4]int  `json:"work_area"`
	Scale    float64 `json:"scale"`
	Internal bool    `json:"internal"`
	Origin   [2]int  `json:"origin"`
}

const (
	maxDisplays = 16
	// maxCoord bounds every edge and size, in points. It is far beyond any
	// desk, and a product of two such numbers and a scale still fits.
	maxCoord = 1 << 20
)

// within says that a box has a size and that all its edges are in bounds.
func (b Box) within() bool {
	near := func(at, size int) bool {
		return at >= -maxCoord && at <= maxCoord && size > 0 && size <= maxCoord && at+size <= maxCoord
	}
	return near(b.X, b.W) && near(b.Y, b.H)
}

func byOrigin(a, b Display) int {
	return cmp.Or(cmp.Compare(a.Origin[0], b.Origin[0]), cmp.Compare(a.Origin[1], b.Origin[1]))
}

// Env identifies a set of screens. A moved Dock changes only the work area
// and stays in the same environment.
func Env(displays []Display) string {
	type screen struct {
		Internal bool    `json:"internal"`
		Origin   [2]int  `json:"origin"`
		Scale    float64 `json:"scale"`
		Size     [2]int  `json:"size"`
	}
	list := []screen{}
	for _, d := range slices.SortedFunc(slices.Values(displays), byOrigin) {
		list = append(list, screen{d.Internal, d.Origin, d.Scale, d.Size})
	}
	raw, _ := json.Marshal(list)
	return fs.Hash(raw)[:16]
}

// EnvName is the name shown to the researcher.
func EnvName(displays []Display) string {
	var sizes []string
	for _, d := range slices.SortedFunc(slices.Values(displays), byOrigin) {
		sizes = append(sizes, fmt.Sprintf("%d×%d", d.Size[0], d.Size[1]))
	}
	count := map[int]string{1: "单屏", 2: "双屏"}[len(sizes)]
	if count == "" {
		count = fmt.Sprintf("%d 屏", len(sizes))
	}
	return count + " " + strings.Join(sizes, " + ")
}

func primary(displays []Display) int {
	return slices.IndexFunc(displays, func(d Display) bool { return d.Origin == [2]int{} })
}

// The index of a screen is part of a layout, so the order must be the agreed one.
func validDisplays(displays []Display) bool {
	if len(displays) == 0 || len(displays) > maxDisplays || primary(displays) < 0 {
		return false
	}
	for i, d := range displays {
		if !(Box{d.Origin[0], d.Origin[1], d.Size[0], d.Size[1]}).within() || !d.area().within() || d.Scale <= 0 || i > 0 && byOrigin(displays[i-1], d) >= 0 {
			return false
		}
	}
	return true
}
