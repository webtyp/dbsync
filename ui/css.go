//go:build !wasm

package ui

import (
	"webtyp.com/css"
	"webtyp.com/widget"
	"webtyp.com/widgetstyle"
)

// RenderCSS is the stylesheet of both widgets. It is a package function, not a
// method: the widgets are unexported, so the asset build can only reach their
// styles through the package.
func RenderCSS() *css.Stylesheet {
	return css.NewStylesheet(
		(&indicator{}).sheet().Stylesheet(),
		(&tray{}).sheet().Stylesheet(),
	)
}

func (i *indicator) sheet() *widgetstyle.Sheet {
	return widgetstyle.For(i).
		Root(widgetstyle.Row(widgetstyle.Space1)).
		Part(partToggle,
			widgetstyle.Button(widgetstyle.Bare),
			widgetstyle.Row(widgetstyle.Space1),
			widgetstyle.Anchor(),
		).
		Part(partLabel,
			widgetstyle.FontSize(widgetstyle.TextSm),
			widgetstyle.Anchor(),
		).
		When(widget.Open, partLabel, widgetstyle.As(widgetstyle.DangerWash))
}

func (t *tray) sheet() *widgetstyle.Sheet {
	return widgetstyle.For(t).
		Root(widgetstyle.Stack(widgetstyle.Space4)).
		Part(partRow,
			widgetstyle.Row(widgetstyle.Space3),
			widgetstyle.ControlBox(),
		).
		Part(partReason, widgetstyle.Grow()).
		Part(partEmpty,
			widgetstyle.ControlBox(),
			widgetstyle.FontSize(widgetstyle.TextBase),
			widgetstyle.CenterContent(),
		)
}
