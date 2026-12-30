"""Writes internal/assist/popular.txt: how common programs are among Arch Linux users.

    nix search --json nixpkgs ^ >all.json
    python3 nix/popular.py all.json >internal/assist/popular.txt
"""

import json
import re
import sys
import urllib.request

API = "https://pkgstats.archlinux.de/api/packages"
PAGE = 10000
LEAST = 0.5  # percent; rarer programs hardly change the order
DESKTOPS = ("kdePackages", "xfce", "mate", "cinnamon")
# Programs that have a different name in Nixpkgs.
NAMES = {
    "7zip": "_7zz",
    "apache": "apacheHttpd",
    "bitwarden": "bitwarden-desktop",
    "dolphin": "kdePackages.dolphin",
    "joplin-appimage": "joplin-desktop",
    "make": "gnumake",
    "network-manager-applet": "networkmanagerapplet",
    "nvtop": "nvtopPackages.full",
    "qemu-base": "qemu",
    "rust": "rustc",
    "transmission-gtk": "transmission_4-gtk",
    "transmission-qt": "transmission_4-qt",
    "visual-studio-code-bin": "vscode",
    "zed": "zed-editor",
}
HEAD = """\
# How many of 100 Arch Linux computers have a program, by its name in Nixpkgs.
# Made by nix/popular.py from https://pkgstats.archlinux.de ({month}).
# Unlike the rest of noa, this file is licensed under CC BY-SA 4.0:
# https://creativecommons.org/licenses/by-sa/4.0/
"""


def popularity():
    found, offset, total, month = {}, 0, 1, ""
    while offset < total:
        with urllib.request.urlopen(f"{API}?limit={PAGE}&offset={offset}") as answer:
            page = json.load(answer)
        total = page["total"]
        offset += PAGE
        for package in page["packagePopularities"]:
            found[package["name"]] = package["popularity"]
            month = str(package["endMonth"])
    return found, f"{month[:4]}-{month[4:]}"


def main():
    with open(sys.argv[1], encoding="utf-8") as file:
        attributes = [name.split(".", 2)[2] for name in json.load(file)]
    names = {a.lower(): a for a in attributes if "." not in a}
    for attribute in attributes:
        group, _, name = attribute.partition(".")
        if group in DESKTOPS and "." not in name:
            names.setdefault(name.lower(), attribute)
    counts, month = popularity()
    result = {}
    for arch, percent in counts.items():
        plain = re.sub(r"-(bin|git|fresh|stable|appimage)$", "", arch)
        name = NAMES.get(arch) or names.get(arch) or names.get(plain)
        if name and percent >= LEAST:
            result[name] = max(percent, result.get(name, 0))
    print(HEAD.format(month=month), end="")
    for name in sorted(result):
        print(name, f"{result[name]:.1f}")


main()
