{
  description = "Two programs that use a Kelp package";

  inputs = {
    kelp.url = "github:purplenoodlesoop/kelp";
    greeting = {
      url = "path:../greeting";
      inputs.kelp.follows = "kelp";
    };
  };

  outputs =
    { kelp, greeting, ... }:
    kelp.lib.project {
      src = ./.;
      main = {
        greet = "Greet";
        greet-all = "GreetAll";
      };
      packages = [ greeting ];
      testFiles."names.txt" = ./names.txt;
    };
}
