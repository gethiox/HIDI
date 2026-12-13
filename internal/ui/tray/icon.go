package tray

import (
	"image"
	"sync"

	"github.com/gethiox/HIDI/internal/assets/icon"
)

// Icon draws the icon for a look, size pixels wide and high: HIDI's own
// icon in the colours of the state. While HIDI is on, the letter in the
// keys is green; in the other half of the blinking of learning mode it is
// yellow. While HIDI is off the keys are grey and show no letter, and for
// a HIDI that is not running the whole icon is faint as well.
func Icon(look Look, size int) *image.NRGBA {
	switch look {
	case LookOn:
		return icon.Render(size, icon.On)
	case LookLearning:
		return icon.Render(size, icon.Learning)
	case LookStopped:
		return icon.Fade(icon.Render(size, icon.Off), 0.45)
	}
	return icon.Render(size, icon.Off)
}

// iconKey names one drawing of the icon.
type iconKey struct {
	look     Look
	size     int
	metering bool
	meter    icon.Meter
}

// drawn keeps the drawings of the icon that were made: a knob that moves
// shows the same few again and again.
var drawn struct {
	sync.Mutex
	images map[iconKey]*image.NRGBA
}

// maxDrawn bounds the drawings kept; there are a few hundred at most.
const maxDrawn = 1024

// ViewIcon draws the icon of a view, size pixels wide and high: [Icon],
// with the bars of the knobs that keys hold over its keys, if the view
// meters one. Drawings are kept; the image is not to be changed.
func ViewIcon(v View, size int) *image.NRGBA {
	key := iconKey{look: v.Look, size: size}
	if v.Metering {
		key.metering, key.meter = true, v.Meter.Rounded(size)
	}
	drawn.Lock()
	defer drawn.Unlock()
	if img := drawn.images[key]; img != nil {
		return img
	}
	if drawn.images == nil || len(drawn.images) >= maxDrawn {
		drawn.images = map[iconKey]*image.NRGBA{}
	}
	var img *image.NRGBA
	if key.metering {
		colours := icon.On
		if v.Look == LookLearning {
			colours = icon.Learning
		}
		img = icon.RenderMeter(size, colours, key.meter)
	} else {
		img = Icon(v.Look, size)
	}
	drawn.images[key] = img
	return img
}
