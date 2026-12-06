# README section recordings

Each main README heading has its own MP4 and matching GIF preview. Recordings now use the interface that best demonstrates each subject instead of presenting every section as a terminal session.

| README section | Recording style | What appears |
|---|---|---|
| Code should explain itself | VS Code + integrated terminal | Checked-in hello program in the editor, then native runtime execution |
| Why Tell? | Browser | The real README explanation and actual hello.tell source |
| Quick start | Terminal | Version check, source validation, first run and source tests |
| The language | VS Code + integrated terminal | Real language examples in the editor and native runtime output |
| What you get | Browser | The repository's collections, objects and standard-library documentation |
| How it works | Browser | Architecture, execution engines and grammar reference |
| The wider Tell toolchain | Browser | Actual Tell Studio and TellC project documentation and native source tree |
| Examples worth opening | Browser | The checked-in examples directory and real Tell source files |
| Documentation | Browser | Documentation directory, language specification and CLI reference |
| Build and test | Terminal | Native Go package tests, vet checks and Tell source tests |
| Project status | Browser | Real GitHub Actions workflow pages and commit history |
| Contributing | Browser | Repository issue tracker, pull requests and engineering audit |
| License | Browser | Checked-in MIT license and third-party notices |

The VS Code clips are captured from desktop sessions with real source files open and the native executable invoked in the integrated terminal. Browser clips are recorded from Chromium while navigating the repository's actual GitHub pages; they are not mock web-app screens. The two terminal clips use VHS to type and execute real commands.

All MP4 masters target **2560 × 1440 at 25 fps**. GIF previews are generated from the matching MP4s. The workflow validates the Tell runtime and example programs before capture, then verifies the dimensions and frame rate of all 13 outputs.

To rebuild the recordings on Linux, install Go, Docker, FFmpeg, VS Code, Xvfb, xdotool, wmctrl, Node.js and Playwright Chromium, then run **./scripts/record-demos.sh**.

Frame-rate normalization is part of the build: recordings captured with variable timestamps are re-encoded to constant 25 fps before the output checks run. This keeps editor, browser and terminal clips consistent without relaxing the resolution or frame-rate validation.
