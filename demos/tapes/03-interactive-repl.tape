Output assets/demos/03-interactive-repl.mp4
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

Type "./releases/tell-linux-amd64 repl"
Enter
Sleep 1s
Type `Let developer be "Ada".`
Enter
Sleep 1s
Type `Say "Hello, {developer}.".`
Enter
Sleep 2s
Type "6 * 7"
Enter
Sleep 2s
Type ":help"
Enter
Sleep 2s
Type ":exit"
Enter
Sleep 1s
