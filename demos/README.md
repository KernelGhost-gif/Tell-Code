# README section demos

Each major README section has its own animated MP4 and matching GIF preview. The recordings are graphical explainers built from vector layouts, animated cards, syntax panels and architecture diagrams—not screen captures of GitHub, VS Code or a terminal.

The current visual system uses a warm editorial palette: ivory and paper backgrounds, charcoal text, terracotta, olive and ochre accents. Typography uses the self-hosted Space Grotesk variable font. Feature cards use Lucide SVG icons embedded into the generated HTML, so neither the typeface nor the icons need to be fetched while the renderer is running.

| README section | Visual treatment | What the animation explains |
|---|---|---|
| Code should explain itself | Syntax and output panels | Sentence-shaped source beside its runtime result |
| Why Tell? | Side-by-side comparison and feature cards | Readable syntax, structure and native execution |
| Quick start | Four-step animated flow | Download, check, run and test |
| The language | Feature map and code panel | Variables, control flow, functions and recursion |
| What you get | Capability cards | Collections, objects, modules, libraries and tooling |
| How it works | Pipeline and execution stack | Source parsing, interpreter, bytecode VM and JIT boundaries |
| The wider Tell toolchain | Orbit diagram and component cards | Go runtime, TellC, Studio and legacy Python roles |
| Examples worth opening | Example cards and recursion flow | Real checked-in example programs and concepts |
| Documentation | Layer map and reference cards | Language specification, runtime guides and engineering notes |
| Build and test | Validation flow and check cards | Go tests, vet, native build and Tell source tests |
| Project status | Maturity cards and boundary stack | What is primary, incremental, experimental or early |
| Contributing | Contribution flow and checklist cards | Explore, understand, implement and verify |
| License | Permission cards and dependency stack | MIT permissions and third-party notices |

The source examples and feature descriptions are based on the repository. The workflow builds and validates the native runtime and representative programs before rendering the graphical explainers. The on-screen source/output examples are explanatory visualisations; the README and linked guides remain the source of truth for exact syntax and runtime limits.

All MP4 masters target **2560 × 1440 at 25 fps**. GIF previews are generated from their matching MP4s. The workflow checks the frame dimensions and frame rate for all 13 outputs.

To rebuild the media on Linux, install Go, Node.js, FFmpeg and Playwright Chromium, then run **./scripts/record-demos.sh**. The graphical renderer is **demos/graphics/render.cjs**.

The workflow installs the pinned-at-major versions of Playwright, Fontsource Space Grotesk and Lucide Static into its temporary build directory. Space Grotesk is distributed under the SIL Open Font License 1.1; Lucide is distributed under the ISC License. Their font and icon assets are embedded in the rendered scenes rather than requested from remote hosts during capture.
