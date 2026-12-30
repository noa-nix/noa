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
        description = "Whether to do that on battery, too.";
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
  };

  config = lib.mkIf cfg.enable {
    environment.systemPackages = [ cfg.package ];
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

    systemd.user = lib.mkIf cfg.prepare.enable {
      slices.noa = {
        description = "Work of noa in the background";
        sliceConfig.CPUWeight = "idle";
      };
      services.noa-prepare = {
        description = "Get the next NixOS update ready";
        unitConfig = {
          ConditionUser = "!@system"; # not for the login screen
          ConditionACPower = lib.mkIf (!cfg.prepare.onBattery) true;
        };
        # noa uses the programs of the system and of the user, such as nix and git
        environment.PATH = lib.mkForce "/run/wrappers/bin:/etc/profiles/per-user/%u/bin:/run/current-system/sw/bin";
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
      timers.noa-prepare = {
        description = "Get the next NixOS update ready";
        wantedBy = [ "timers.target" ];
        timerConfig = {
          OnCalendar = cfg.prepare.dates;
          Persistent = true; # catch up if the computer was off
        };
      };
    };
  };
}
