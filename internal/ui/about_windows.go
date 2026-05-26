package ui

import (
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

const aboutBody = "login2ntfy\n\n" +
	"Send a ntfy notification on login, screen unlock or remote connection " +
	"to a Windows computer.\n\n" +
	"https://github.com/ethanpil/login2ntfy"

const aboutURL = "https://github.com/ethanpil/login2ntfy"

// OpenAbout shows a small modal About dialog.
func OpenAbout(owner walk.Form) error {
	var dlg *walk.Dialog
	var okBtn *walk.PushButton

	decl := Dialog{
		AssignTo: &dlg,
		Title:    "About login2ntfy",
		MinSize:  Size{Width: 400, Height: 0},
		Layout:   VBox{},
		Children: []Widget{
			Label{
				Text:      "login2ntfy",
				Font:      Font{PointSize: 14, Bold: true},
				TextColor: walk.RGB(0, 90, 158),
			},
			Label{
				Text: "Send a ntfy notification on login, screen unlock or remote connection to a Windows computer.",
			},
			LinkLabel{
				Text:        `<a href="` + aboutURL + `">` + aboutURL + `</a>`,
				OnLinkActivated: func(link *walk.LinkLabelLink) {
					_ = openURL(link.URL())
				},
			},
			Composite{
				Layout: HBox{},
				Children: []Widget{
					HSpacer{},
					PushButton{
						AssignTo: &okBtn,
						Text:     "OK",
						OnClicked: func() {
							dlg.Accept()
						},
					},
				},
			},
		},
	}

	if _, err := decl.Run(owner); err != nil {
		return err
	}
	_ = okBtn
	return nil
}
