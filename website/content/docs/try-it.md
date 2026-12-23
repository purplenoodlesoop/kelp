---
title: Try it
section: Look it up
order: 8
---

# Try it

Kelp comes through [Nix](https://nixos.org), which fetches exactly the right version of everything. With Nix installed, in an empty folder:

```
nix flake init -t github:purplenoodlesoop/kelp
nix develop
kelp run Main.kelp
kelp test
```

The first line creates a small program, the second gives you a shell with `kelp` in it, and the last two run the program and its tests.

You don’t have to write the code yourself. The repository has [skills](https://github.com/purplenoodlesoop/kelp/tree/main/skills), instructions that teach Kelp to a coding agent. Ask the agent for something small, and then read the brackets.

Kelp is young. Expect it to change, and don’t put anything important on it yet. When something breaks, [tell us](https://github.com/purplenoodlesoop/kelp/issues).
