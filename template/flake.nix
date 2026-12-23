{
  # Kelp and Go's standard library come compiled from here.
  nixConfig = {
    extra-substituters = [ "https://purplenoodlesoop.cachix.org" ];
    extra-trusted-public-keys = [
      "purplenoodlesoop.cachix.org-1:eEVMG6zK5B9Z84YzrkDn/WrFg/+7StcY2abiRutOhuo="
    ];
  };

  inputs.kelp.url = "github:purplenoodlesoop/kelp";

  outputs =
    { kelp, ... }:
    kelp.lib.project {
      src = ./.;
      main = "Main";
    };
}
