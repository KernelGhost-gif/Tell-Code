Output assets/demos/02-why-tell.mp4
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

Type "sed -n '1,24p' examples/hello.tell"
Enter
Sleep 2s
Type "./releases/tell-linux-amd64 examples/hello.tell"
Enter
Sleep 2s
Type "sed -n '1,42p' examples/features.tell"
Enter
Sleep 2s
Type "./releases/tell-linux-amd64 examples/features.tell"
Enter
Sleep 2s
