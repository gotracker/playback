package settings

type Player string

const (
	PlayerDefault    Player = ""
	PlayerOpenMPT    Player = "openmpt"
	PlayerOpenMPT120 Player = "openmpt1.20"
	PlayerOpenMPT126 Player = "openmpt1.26"
	PlayerOpenMPT130 Player = "openmpt1.30"
	PlayerOpenMPT132 Player = "openmpt1.32"

	PlayerPT2   Player = "pt2"
	PlayerPT23D Player = "pt2.3d"

	PlayerST300 Player = "st3.00"
	PlayerST301 Player = "st3.01"
	PlayerST303 Player = "st3.03"
	PlayerST320 Player = "st3.20"
	PlayerST321 Player = "st3.21"

	PlayerFT206 Player = "ft2.06"
	PlayerFT209 Player = "ft2.09"
	PlayerFT210 Player = "ft2.10"

	PlayerIT106   Player = "it106"
	PlayerIT200   Player = "it200"
	PlayerIT204   Player = "it204"
	PlayerIT207   Player = "it207"
	PlayerIT210   Player = "it210"
	PlayerIT212   Player = "it212"
	PlayerIT214   Player = "it214"
	PlayerIT214P3 Player = "it214p3"
	PlayerIT214P5 Player = "it214p5"
)

func (s *UserSettings) ApplyPlayerDefaults() {
	if s.Player == s.appliedPlayer {
		return
	}

	s.appliedPlayer = s.Player
	s.Player.App().applyDefaults(s)
}

func (player Player) App() PlayerApp {
	switch player {
	case PlayerOpenMPT, PlayerOpenMPT120, PlayerOpenMPT126, PlayerOpenMPT130, PlayerOpenMPT132:
		return desktopApp{version: player}
	case PlayerPT2, PlayerPT23D:
		return proTrackerApp{cia: player == PlayerPT23D}
	case PlayerST300, PlayerST301, PlayerST303, PlayerST320, PlayerST321:
		return screamTrackerApp{version: player}
	case PlayerFT206, PlayerFT209, PlayerFT210:
		return fastTrackerApp{version: player}
	case PlayerIT106, PlayerIT200, PlayerIT204, PlayerIT207, PlayerIT210, PlayerIT212, PlayerIT214, PlayerIT214P3, PlayerIT214P5:
		return impulseTrackerApp{version: player}
	default:
		return defaultApp{}
	}
}
