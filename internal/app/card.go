package app

import "github.com/egoist/mygo/ui"

func Card(c *ui.Context, title string, children func()) ui.Element {
	t := c.Theme()
	return ui.Column(c).
		Background(t.Surface).
		Padding(t.Space(4)).
		Radius(t.Radius * 2).
		Grow(1).
		Basis(0).
		MinWidth(0).
		Gap(t.Space(3)).
		Children(func() {
			if title != "" {
				ui.Text(c, title).FontSize(t.Rem(1.15))
			}
			ui.Column(c).
				WidthPercent(100).
				Grow(1).
				MinHeight(0).
				Gap(t.Space(2)).
				Children(children)
		})
}
