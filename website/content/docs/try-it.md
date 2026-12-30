---
title: Try it
section: Look it up
order: 8
---

# Try it

Kelp comes through [Nix](https://nixos.org), which fetches exactly the right version of everything. With Nix installed, run these in an empty folder:

```
nix flake init -t github:purplenoodlesoop/kelp
git init && git add .
nix run . -- Ann
nix flake check
```

The first line creates a small program, and the second is there because Nix sees only what git knows. The last two run the program and its tests. [Your project](/docs/project) has the other commands.

You don’t have to write the code yourself. A project made this way brings Kelp’s [skills](https://github.com/purplenoodlesoop/kelp/tree/main/skills), instructions that teach Kelp to a coding agent; Claude Code asks once whether it may use them. Ask the agent for something small, and then read the brackets.

When something breaks or puzzles you, [tell us](https://github.com/purplenoodlesoop/kelp/issues).
