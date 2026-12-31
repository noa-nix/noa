# Installs noa for all users. Options: https://noa-nix.github.io/configuration/
self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.programs.noa;
  # noa uses the programs of the system and of the user, such as nix and git
  path = lib.mkForce "/run/wrappers/bin:/etc/profiles/per-user/%u/bin:/run/current-system/sw/bin";
  yaml = pkgs.formats.yaml { };
in
{
  options.programs.noa = {
    enable = lib.mkEnableOption "noa, the plain-language assistant for NixOS";
    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalMD "the package of the noa flake";
      description = "The noa package to use.";
    };
    settings = lib.mkOption {
      inherit (yaml) type;
      default = { };
      example.inputs = [ "nixpkgs" ];
      description = "Settings for all users, written to /etc/noa/config.yaml.";
    };
    prepare = {
      enable = lib.mkEnableOption "a timer that gets the next update ready, without switching to it";
      dates = lib.mkOption {
        type = lib.types.str;
        default = "12:00";
        example = "Mon 09:00";
        description = "When to do that, in the format of {manpage}`systemd.time(7)`. If the computer is off then, it happens after the next login.";
      };
      onBattery = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = "Whether to do that on battery, too. Otherwise it waits until the computer is plugged in.";
      };
      idleBuilds = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = ''
          Whether everything that Nix builds on this computer only gets the
          processor time that no other program wants. This also holds for builds
          that you start yourself, because the Nix daemon runs all of them.
        '';
      };
    };
    tray.enable = lib.mkEnableOption ''
      an icon in the system tray while an update is ready. This also turns on
      {option}`programs.noa.prepare.enable`, which finds the updates'';
  };

  config = lib.mkIf cfg.enable {
    environment.systemPackages = [ cfg.package ];
    programs.noa.prepare.enable = lib.mkIf cfg.tray.enable (lib.mkDefault true);
    environment.etc."noa/config.yaml" = lib.mkIf (cfg.settings != { }) {
      source = yaml.generate "noa-config.yaml" cfg.settings;
    };

    # The policy alone does not help: the kernel first divides the time between
    # the groups of system services and of users, and both get the same
    nix = lib.mkIf (cfg.prepare.enable && cfg.prepare.idleBuilds) {
      daemonCPUSchedPolicy = lib.mkDefault "idle";
      daemonIOSchedClass = lib.mkDefault "idle";
    };
    systemd.slices.nixdaemon = lib.mkIf (cfg.prepare.enable && cfg.prepare.idleBuilds) {
      description = "Builds of Nix, when nothing else needs the processor";
      sliceConfig.CPUWeight = "idle";
    };
    systemd.services.nix-daemon = lib.mkIf (cfg.prepare.enable && cfg.prepare.idleBuilds) {
      serviceConfig.Slice = lib.mkDefault "nixdaemon.slice";
    };

    systemd.user.services.noa-tray = lib.mkIf cfg.tray.enable {
      description = "Icon that shows when a NixOS update is ready";
      wantedBy = [ "graphical-session.target" ];
      partOf = [ "graphical-session.target" ];
      after = [ "graphical-session.target" ];
      unitConfig.ConditionUser = "!@system"; # not for the login screen
      environment.PATH = path;
      serviceConfig = {
        ExecStart = "${lib.getExe cfg.package} tray";
        Restart = "on-failure";
        RestartSec = 5;
      };
    };

    systemd.user.slices.noa = lib.mkIf cfg.prepare.enable {
      description = "Work of noa in the background";
      sliceConfig.CPUWeight = "idle";
    };
    systemd.user.services.noa-prepare = lib.mkIf cfg.prepare.enable {
      description = "Get the next NixOS update ready";
      unitConfig.ConditionUser = "!@system"; # not for the login screen
      environment.PATH = path;
      environment.NOA_PREPARE_NEEDS_POWER = lib.mkIf (!cfg.prepare.onBattery) "1";
      serviceConfig = {
        Type = "oneshot";
        ExecStart = "${lib.getExe cfg.package} prepare";
        Slice = "noa.slice";
        CPUSchedulingPolicy = "idle";
        IOSchedulingClass = "idle";
      };
      # An update that noa itself activates must not start or stop it
      restartIfChanged = false;
    };
    systemd.user.timers.noa-prepare = lib.mkIf cfg.prepare.enable {
      description = "Get the next NixOS update ready";
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnCalendar = cfg.prepare.dates;
        Persistent = true; # catch up if the computer was off
      };
    };
    # The service waits while the computer is on battery. This starts it again
    # if the user logged out meanwhile
    systemd.user.paths.noa-prepare = lib.mkIf (cfg.prepare.enable && !cfg.prepare.onBattery) {
      description = "Catch up on getting the next NixOS update ready";
      wantedBy = [ "paths.target" ];
      unitConfig.ConditionUser = "!@system";
      pathConfig.PathExists = "%S/noa/owed";
    };
  };
}
