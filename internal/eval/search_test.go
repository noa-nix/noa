package eval

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// searches lists what people type and programs of which one has to be among
// the first five results.
var searches = map[string]string{
	"video player":      "vlc mpv",
	"music player":      "spotify strawberry audacious rhythmbox kdePackages.elisa",
	"pdf viewer":        "kdePackages.okular evince zathura",
	"web browser":       "firefox chromium",
	"text editor":       "vim neovim kdePackages.kate nano",
	"code editor":       "vscode vscodium zed-editor",
	"image editor":      "gimp krita",
	"photo manager":     "digikam darktable shotwell",
	"password manager":  "keepassxc bitwarden-desktop",
	"email client":      "thunderbird",
	"screenshot":        "kdePackages.spectacle flameshot",
	"file manager":      "kdePackages.dolphin nautilus thunar",
	"torrent":           "qbittorrent transmission_4-gtk",
	"office":            "libreoffice libreoffice-fresh",
	"terminal emulator": "kitty alacritty kdePackages.konsole",
	"disk usage":        "ncdu kdePackages.filelight duf dust",
	"system monitor":    "btop htop kdePackages.plasma-systemmonitor",
	"vlc":               "vlc",
	"firefox":           "firefox",
}

// others were only looked at when the order was mostly settled.
var others = map[string]string{
	"video editor":          "kdePackages.kdenlive shotcut",
	"screen recorder":       "obs-studio simplescreenrecorder gpu-screen-recorder",
	"backup":                "borgbackup restic timeshift",
	"messenger":             "signal-desktop telegram-desktop",
	"archive manager":       "kdePackages.ark file-roller",
	"ebook reader":          "calibre foliate",
	"drawing":               "krita inkscape drawing pinta",
	"3d modeling":           "blender",
	"partition editor":      "gparted kdePackages.partitionmanager",
	"download manager":      "aria2 kdePackages.kget",
	"note taking":           "obsidian joplin-desktop",
	"calculator":            "kdePackages.kcalc gnome-calculator qalculate-gtk",
	"ftp client":            "filezilla",
	"audio editor":          "audacity tenacity",
	"process viewer":        "htop btop",
	"version control":       "git",
	"download videos":       "yt-dlp",
	"virtual machine":       "virtualbox virt-manager qemu",
	"a program to burn cds": "kdePackages.k3b brasero",
}

// fresh was written last. The order was not changed for it.
var fresh = map[string]string{
	"podcast":              "gnome-podcasts kdePackages.kasts gpodder",
	"rss reader":           "newsboat liferea kdePackages.akregator fluent-reader",
	"remote desktop":       "remmina kdePackages.krdc rustdesk anydesk",
	"game launcher":        "lutris heroic prismlauncher steam",
	"photo editing":        "gimp darktable rawtherapee digikam",
	"record my screen":     "obs-studio simplescreenrecorder gpu-screen-recorder wf-recorder",
	"spreadsheet":          "gnumeric libreoffice libreoffice-fresh kdePackages.calligra",
	"clipboard manager":    "copyq cliphist wl-clipboard clipse parcellite",
	"finance":              "gnucash kmymoney homebank skrooge",
	"scan documents":       "simple-scan kdePackages.skanlite naps2 kdePackages.skanpage",
	"markdown editor":      "ghostwriter apostrophe marktext kdePackages.ghostwriter",
	"network scanner":      "nmap",
	"json processor":       "jq",
	"sync files":           "syncthing rsync rclone nextcloud-client unison",
	"usb stick with linux": "ventoy ventoy-full kdePackages.isoimagewriter usbimager popsicle mediawriter",
}

func TestSearches(t *testing.T) {
	if os.Getenv("NOA_EVAL") == "" {
		t.Skip("set NOA_EVAL=1")
	}
	s := open(t, request{})
	for name, set := range map[string]map[string]string{"tuned": searches, "others": others, "fresh": fresh} {
		good := 0
		for words, want := range set {
			found, _, err := s.FindPrograms(t.Context(), words, 5)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, p := range found {
				names = append(names, p.Name)
			}
			if slices.ContainsFunc(strings.Fields(want), func(n string) bool { return slices.Contains(names, n) }) {
				good++
			} else {
				t.Logf("%s: missing for %q: %v", name, words, names)
			}
		}
		if t.Logf("%s: %d of %d", name, good, len(set)); good*10 < len(set)*7 {
			t.Errorf("%s: too few good results", name)
		}
	}
}
