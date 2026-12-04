Output assets/demos/11-project-status.mp4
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

Type "git log -1 --oneline"
Enter
Sleep 2s
Type "grep -n '^## ' docs/ENGINEERING_AUDIT.md"
Enter
Sleep 2s
Type "sed -n '1,48p' docs/ENGINEERING_AUDIT.md"
Enter
Sleep 2s
Type "./releases/tell-linux-amd64 --version"
Enter
Sleep 2s
