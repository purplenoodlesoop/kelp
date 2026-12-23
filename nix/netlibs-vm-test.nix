# The tests of the libraries for a Linux system, Lib.WireGuard, Lib.Network,
# Lib.Firewall and Lib.DBus, in a virtual machine, which they need root for.
{ pkgs, kelp }:
let
  tests = import ./program.nix { inherit pkgs kelp; } {
    src = ../tests/netlibs;
    name = "netlibs";
    mains = { };
  };
in
pkgs.testers.runNixOSTest {
  name = "netlibs";
  nodes.machine = {
    boot.kernelModules = [
      "nf_tables"
      "tun"
      "wireguard"
    ];
    environment.systemPackages = [ kelp ];
    security.polkit.enable = true;
    # The name that DBusTest takes for its own service.
    services.dbus.packages = [
      (pkgs.writeTextDir "share/dbus-1/system.d/org.example.Bell.conf" ''
        <!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-BUS Bus Configuration 1.0//EN"
          "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
        <busconfig>
          <policy user="root">
            <allow own="org.example.Bell"/>
            <allow send_destination="org.example.Bell"/>
          </policy>
        </busconfig>
      '')
    ];
  };
  testScript = ''
    failed = []

    # All the module's tests, since it excepts none. The other modules run whatever became of them.
    def tests(module, directory, user):
        with subtest(module):
            status, output = machine.execute(
                f"runuser -u {user} -- kelp compile-module run-tests --except --timeout 100s"
                f" --tests {directory} --out $(runuser -u {user} -- mktemp -d) 2>&1"
            )
            print(output)
            if status != 0 or "PASS " not in output:
                failed.append(module)

    machine.wait_for_unit("multi-user.target")
    ${pkgs.lib.concatStrings (
      pkgs.lib.mapAttrsToList (module: directory: ''
        tests("${module}", "${directory}", "${if module == "UnprivilegedTest" then "nobody" else "root"}")
      '') tests.testBinaries
    )}
    assert not failed, f"tests failed in {failed}"
  '';
}
