# The tests of the network libraries, Lib.WireGuard, Lib.Network and
# Lib.Firewall, on the kernel of a virtual machine, which they need root for.
{ pkgs, kelp }:
let
  tests = import ./build-program.nix { inherit pkgs kelp; } {
    src = ../tests/netlibs;
    main = null;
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
  };
  testScript = ''
    def tests(module, directory, user):
        with subtest(module):
            print(machine.succeed(
                f"runuser -u {user} -- kelp compile-module run-tests --timeout 100s"
                f" --tests {directory} --out $(runuser -u {user} -- mktemp -d) 2>&1"
            ))

    machine.wait_for_unit("multi-user.target")
    ${pkgs.lib.concatStrings (
      pkgs.lib.mapAttrsToList (module: directory: ''
        tests("${module}", "${directory}", "${if module == "UnprivilegedTest" then "nobody" else "root"}")
      '') tests.testBinaries
    )}
  '';
}
