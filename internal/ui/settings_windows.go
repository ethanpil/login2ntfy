package ui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"

	"github.com/login2ntfy/login2ntfy/internal/autostart"
	"github.com/login2ntfy/login2ntfy/internal/config"
	"github.com/login2ntfy/login2ntfy/internal/ntfyclient"
)

// OnSaved is invoked after a successful save with the new Settings.
type OnSaved func(config.Settings)

var dialogOpen atomic.Bool

const priorityTooltip = "ntfy notification priority. 1 = Min (silent, no badge), " +
	"3 = Default, 5 = Max (sound + vibration + bypass quiet mode)."

// widgets bundles every form control so handlers can read state without a
// 20-argument helper.
type widgets struct {
	server, topic                      *walk.LineEdit
	user, password, token              *walk.LineEdit
	logonText, unlockText, rdpText     *walk.LineEdit
	auth                               *walk.ComboBox
	logon, unlock, rdp, autostart      *walk.CheckBox
	incEvent, incUser, incHost         *walk.CheckBox
	incTime, incRemote                 *walk.CheckBox
	prioritySlider                     *walk.Slider
	priorityValueLabel                 *walk.Label
	cooldown                           *walk.NumberEdit
	basicGroup, tokenGroup             *walk.Composite
}

// OpenSettings shows the settings dialog. Re-entrant calls are no-ops while
// a dialog is already visible.
func OpenSettings(owner walk.Form, current config.Settings, onSaved OnSaved, icon *walk.Icon) error {
	if !dialogOpen.CompareAndSwap(false, true) {
		return nil
	}
	defer dialogOpen.Store(false)

	var dlg *walk.Dialog
	w := &widgets{}

	authOptions := []string{"None", "Basic", "Token"}
	authIndex := authToIndex(current.AuthMode)

	dlgDecl := Dialog{
		AssignTo: &dlg,
		Title:    "login2ntfy — Settings",
		Icon:     icon,
		MinSize:  Size{Width: 640, Height: 0},
		Layout:   VBox{},
		Children: []Widget{
			// Top: two side-by-side columns (Connection | Notify+Include stacked)
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					// LEFT COLUMN: Connection (with Priority/Cooldown at bottom)
					GroupBox{
						Title:  "Connection",
						Layout: VBox{},
						Children: []Widget{
							Composite{
								Layout: Grid{Columns: 2, MarginsZero: true},
								Children: []Widget{
									Label{Text: "Server URL:"},
									LineEdit{AssignTo: &w.server, Text: current.Server, CueBanner: "https://ntfy.sh"},
									Label{Text: "Topic:"},
									LineEdit{AssignTo: &w.topic, Text: current.Topic, CueBanner: "my-secret-topic"},
									Label{Text: "Auth:"},
									ComboBox{
										AssignTo:     &w.auth,
										Model:        authOptions,
										CurrentIndex: authIndex,
										OnCurrentIndexChanged: func() {
											idx := w.auth.CurrentIndex()
											w.basicGroup.SetEnabled(idx == 1)
											w.tokenGroup.SetEnabled(idx == 2)
										},
									},
								},
							},
							Composite{
								AssignTo: &w.basicGroup,
								Layout:   Grid{Columns: 2, MarginsZero: true},
								Enabled:  authIndex == 1,
								Children: []Widget{
									Label{Text: "Username:"},
									LineEdit{AssignTo: &w.user, Text: current.Username},
									Label{Text: "Password:"},
									LineEdit{AssignTo: &w.password, Text: current.Password, PasswordMode: true},
								},
							},
							Composite{
								AssignTo: &w.tokenGroup,
								Layout:   Grid{Columns: 2, MarginsZero: true},
								Enabled:  authIndex == 2,
								Children: []Widget{
									Label{Text: "Token:"},
									LineEdit{AssignTo: &w.token, Text: current.Token, PasswordMode: true},
								},
							},
							VSpacer{},
							// Priority slider row
							Composite{
								Layout: HBox{MarginsZero: true},
								Children: []Widget{
									Label{Text: "Priority:", ToolTipText: priorityTooltip},
									Label{Text: "1"},
									Slider{
										AssignTo:    &w.prioritySlider,
										MinValue:    1,
										MaxValue:    5,
										Value:       current.Priority,
										ToolTipText: priorityTooltip,
										MinSize:     Size{Width: 100},
										OnValueChanged: func() {
											w.priorityValueLabel.SetText(strconv.Itoa(w.prioritySlider.Value()))
										},
									},
									Label{Text: "5"},
									Label{Text: "="},
									Label{
										AssignTo: &w.priorityValueLabel,
										Text:     strconv.Itoa(current.Priority),
										MinSize:  Size{Width: 16},
										Font:     Font{Bold: true},
									},
								},
							},
							// Cooldown row
							Composite{
								Layout: HBox{MarginsZero: true},
								Children: []Widget{
									Label{Text: "Cooldown (min):"},
									NumberEdit{
										AssignTo:    &w.cooldown,
										MinValue:    0,
										MaxValue:    60,
										Decimals:    0,
										Value:       float64(current.CooldownMinutes),
										MinSize:     Size{Width: 60},
										MaxSize:     Size{Width: 80},
										ToolTipText: "After a notification, another one will not be sent, even for new events, until the cooldown period has passed. 0 disables.",
									},
									HSpacer{},
								},
							},
						},
					},
					// RIGHT COLUMN: Notify on (top) + Include (below), anchored to top
					Composite{
						Layout: VBox{MarginsZero: true},
						Children: []Widget{
							GroupBox{
								Title:  "Notify on",
								Layout: VBox{},
								Children: []Widget{
									Composite{
										Layout: HBox{MarginsZero: true},
										Children: []Widget{
											CheckBox{AssignTo: &w.logon, Text: "Logon", Checked: current.NotifyLogon, MinSize: Size{Width: 70}},
											LineEdit{AssignTo: &w.logonText, Text: current.LogonText, CueBanner: "Custom title (optional)"},
										},
									},
									Composite{
										Layout: HBox{MarginsZero: true},
										Children: []Widget{
											CheckBox{AssignTo: &w.unlock, Text: "Unlock", Checked: current.NotifyUnlock, MinSize: Size{Width: 70}},
											LineEdit{AssignTo: &w.unlockText, Text: current.UnlockText, CueBanner: "Custom title (optional)"},
										},
									},
									Composite{
										Layout: HBox{MarginsZero: true},
										Children: []Widget{
											CheckBox{AssignTo: &w.rdp, Text: "RDP", Checked: current.NotifyRDP, MinSize: Size{Width: 70}},
											LineEdit{AssignTo: &w.rdpText, Text: current.RDPText, CueBanner: "Custom title (optional)"},
										},
									},
								},
							},
							GroupBox{
								Title:  "Include in message body",
								Layout: HBox{},
								Children: []Widget{
									Composite{
										Layout: Grid{Columns: 2, MarginsZero: true},
										Children: []Widget{
											CheckBox{AssignTo: &w.incEvent, Text: "Event", Checked: current.IncludeEvent, ToolTipText: "Include the event type line, e.g. \"Event: Logon\""},
											CheckBox{AssignTo: &w.incUser, Text: "User", Checked: current.IncludeUser, ToolTipText: "Include DOMAIN\\user"},
											CheckBox{AssignTo: &w.incHost, Text: "Host", Checked: current.IncludeHost, ToolTipText: "Include this machine's hostname"},
											CheckBox{AssignTo: &w.incTime, Text: "Time", Checked: current.IncludeTime, ToolTipText: "Include the ISO 8601 timestamp"},
											CheckBox{AssignTo: &w.incRemote, Text: "Remote IP", Checked: current.IncludeRemote, ToolTipText: "Include the remote IP for RDP events"},
										},
									},
									HSpacer{},
								},
							},
							VSpacer{},
						},
					},
				},
			},
			// Autostart + button row share one line
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					CheckBox{AssignTo: &w.autostart, Text: "Start with Windows", Checked: current.Autostart},
					HSpacer{},
					PushButton{
						Text: "Send test",
						OnClicked: func() {
							s := w.read()
							if err := validate(s); err != nil {
								walk.MsgBox(dlg, "Invalid settings", err.Error(), walk.MsgBoxIconWarning|walk.MsgBoxOK)
								return
							}
							go func() {
								err := runTest(s)
								dlg.Synchronize(func() {
									if err != nil {
										walk.MsgBox(dlg, "Test failed", err.Error(), walk.MsgBoxIconError|walk.MsgBoxOK)
									} else {
										walk.MsgBox(dlg, "Test", "Sent successfully.", walk.MsgBoxIconInformation|walk.MsgBoxOK)
									}
								})
							}()
						},
					},
					PushButton{
						Text: "About",
						OnClicked: func() {
							_ = OpenAbout(dlg)
						},
					},
					PushButton{
						Text: "OK",
						OnClicked: func() {
							s := w.read()
							if err := validate(s); err != nil {
								walk.MsgBox(dlg, "Invalid settings", err.Error(), walk.MsgBoxIconWarning|walk.MsgBoxOK)
								return
							}
							if err := config.Save(s); err != nil {
								walk.MsgBox(dlg, "Save failed", err.Error(), walk.MsgBoxIconError|walk.MsgBoxOK)
								return
							}
							if err := applyAutostart(s.Autostart); err != nil {
								walk.MsgBox(dlg, "Autostart change failed", err.Error(), walk.MsgBoxIconWarning|walk.MsgBoxOK)
							}
							w.password.SetText("")
							w.token.SetText("")
							if onSaved != nil {
								onSaved(s)
							}
							dlg.Accept()
						},
					},
					PushButton{
						Text: "Cancel",
						OnClicked: func() {
							w.password.SetText("")
							w.token.SetText("")
							dlg.Cancel()
						},
					},
				},
			},
		},
	}
	if _, err := dlgDecl.Run(owner); err != nil {
		return err
	}
	return nil
}

func authToIndex(mode string) int {
	switch mode {
	case config.AuthBasic:
		return 1
	case config.AuthToken:
		return 2
	default:
		return 0
	}
}

func indexToAuth(i int) string {
	switch i {
	case 1:
		return config.AuthBasic
	case 2:
		return config.AuthToken
	default:
		return config.AuthNone
	}
}

func (w *widgets) read() config.Settings {
	s := config.Settings{
		Server:          strings.TrimSpace(w.server.Text()),
		Topic:           strings.TrimSpace(w.topic.Text()),
		AuthMode:        indexToAuth(w.auth.CurrentIndex()),
		Username:        w.user.Text(),
		Password:        w.password.Text(),
		Token:           w.token.Text(),
		NotifyLogon:     w.logon.Checked(),
		NotifyUnlock:    w.unlock.Checked(),
		NotifyRDP:       w.rdp.Checked(),
		Autostart:       w.autostart.Checked(),
		Priority:        w.prioritySlider.Value(),
		CooldownMinutes: int(w.cooldown.Value()),
		LogonText:       strings.TrimSpace(w.logonText.Text()),
		UnlockText:      strings.TrimSpace(w.unlockText.Text()),
		RDPText:         strings.TrimSpace(w.rdpText.Text()),
		IncludeEvent:    w.incEvent.Checked(),
		IncludeUser:     w.incUser.Checked(),
		IncludeHost:     w.incHost.Checked(),
		IncludeTime:     w.incTime.Checked(),
		IncludeRemote:   w.incRemote.Checked(),
	}
	if s.AuthMode != config.AuthBasic {
		s.Username = ""
		s.Password = ""
	}
	if s.AuthMode != config.AuthToken {
		s.Token = ""
	}
	return s
}

func validate(s config.Settings) error {
	if s.Server == "" {
		return errors.New("server URL is required")
	}
	u, err := url.Parse(s.Server)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("server URL must start with http:// or https://")
	}
	if s.Topic == "" {
		return errors.New("topic is required")
	}
	if strings.ContainsAny(s.Topic, " \t\r\n") {
		return errors.New("topic must not contain whitespace")
	}
	switch s.AuthMode {
	case config.AuthBasic:
		if s.Username == "" || s.Password == "" {
			return errors.New("basic auth requires both username and password")
		}
	case config.AuthToken:
		if s.Token == "" {
			return errors.New("token auth requires a token")
		}
	}
	if s.Priority < 1 || s.Priority > 5 {
		return errors.New("priority must be between 1 and 5")
	}
	if s.CooldownMinutes < 0 || s.CooldownMinutes > 60 {
		return errors.New("cooldown must be between 0 and 60 minutes")
	}
	return nil
}

func runTest(s config.Settings) error {
	client, err := ntfyclient.New(ntfyclient.Options{
		Server:    s.Server,
		Topic:     s.Topic,
		AuthMode:  s.AuthMode,
		Username:  s.Username,
		Password:  s.Password,
		Token:     s.Token,
		UserAgent: "login2ntfy/test",
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return client.Send(ctx, ntfyclient.Message{
		Title:    "login2ntfy: Test",
		Body:     fmt.Sprintf("Test from settings dialog at %s", time.Now().Format(time.RFC3339)),
		Priority: s.Priority,
		Tags:     []string{"white_check_mark"},
	})
}

func applyAutostart(enabled bool) error {
	if enabled {
		return autostart.Enable()
	}
	return autostart.Disable()
}
