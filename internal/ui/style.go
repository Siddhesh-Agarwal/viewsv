package ui

import "github.com/charmbracelet/lipgloss"

var (
	styleHeader        = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117"))
	styleGutter        = lipgloss.NewStyle().Foreground(lipgloss.Color("242"))
	styleGutterCur     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255"))
	styleSep           = lipgloss.NewStyle().Foreground(lipgloss.Color("239"))
	styleCurrent       = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("62")).Foreground(lipgloss.Color("231"))
	styleMatch         = lipgloss.NewStyle().Background(lipgloss.Color("220")).Foreground(lipgloss.Color("0"))
	styleCurrentMatch  = lipgloss.NewStyle().Bold(true).Underline(true).Background(lipgloss.Color("208")).Foreground(lipgloss.Color("0"))
	styleSelected      = lipgloss.NewStyle().Background(lipgloss.Color("24")).Foreground(lipgloss.Color("252"))
	styleSelectedMatch = lipgloss.NewStyle().Background(lipgloss.Color("67")).Foreground(lipgloss.Color("231"))
	styleStatus        = lipgloss.NewStyle().Background(lipgloss.Color("236")).Foreground(lipgloss.Color("252"))
	styleTitle         = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117"))
	styleError         = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("196"))
	styleDim           = lipgloss.NewStyle().Foreground(lipgloss.Color("242"))
	styleBox           = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("62")).Padding(1, 2)
)
