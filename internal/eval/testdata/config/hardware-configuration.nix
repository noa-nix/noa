{ modulesPath, ... }:

{
  imports = [ "${modulesPath}/installer/scan/not-detected.nix" ];
  boot.initrd.availableKernelModules = [
    "nvme"
    "xhci_pci"
  ];
  fileSystems."/" = {
    device = "/dev/disk/by-label/nixos";
    fsType = "ext4";
  };
  fileSystems."/boot" = {
    device = "/dev/disk/by-label/boot";
    fsType = "vfat";
  };
}
