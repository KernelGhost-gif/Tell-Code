Output assets/demos/09-documentation.mp4
Set Shell bash
Set Width 2560
Set Height 1440
Set FontSize 30
Set FontFamily "Monospace"
Set Framerate 60
Set Theme "Catppuccin Mocha"
Set Padding 44
Set Margin 44
Set MarginFill "#0b1020"
Set BorderRadius 18
Set WindowBar Colorful
Set CursorBlink false
Set TypingSpeed 45ms
Hide
Type "export PS1='tell › '"
Enter
Type "clear"
Enter
Show

Type "find docs -maxdepth 1 -type f -name '*.md' -printf '%f\\n' | sort"
Enter
Sleep 2s
Type "sed -n '1,46p' docs/LANGUAGE_SPECIFICATION.md"
Enter
Sleep 2s
Type "sed -n '1,42p' docs/EXECUTION_ENGINES.md"
Enter
Sleep 2s
Type "sed -n '1,38p' docs/CLI_REFERENCE.md"
Enter
Sleep 2s
