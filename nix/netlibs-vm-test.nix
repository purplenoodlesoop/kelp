# The tests of the network libraries, Lib.WireGuard, Lib.Network and
# Lib.Firewall, on the kernel of a virtual machine, which they need root for.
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
  };
  testScript = ''
    # All the module's tests, since it excepts none.
    def tests(module, directory, user):
        with subtest(module):
            output = machine.succeed(
                f"runuser -u {user} -- kelp compile-module run-tests --except --timeout 100s"
                f" --tests {directory} --out $(runuser -u {user} -- mktemp -d) 2>&1"
            )
            print(output)
            assert "PASS " in output, "no test ran"

    machine.wait_for_unit("multi-user.target")
    ${pkgs.lib.concatStrings (
      pkgs.lib.mapAttrsToList (module: directory: ''
        tests("${module}", "${directory}", "${if module == "UnprivilegedTest" then "nobody" else "root"}")
      '') tests.testBinaries
    )}
  '';
}
