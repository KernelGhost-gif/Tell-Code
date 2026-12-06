Output assets/demos/10-build-and-test.mp4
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

Type "cd native && go test ./cmd/tell ./internal/ast ./internal/bytecode ./internal/compiler ./internal/diagnostic ./internal/lexer ./internal/optimizer ./internal/parser ./internal/pipeline ./internal/semantic ./internal/types"
Enter
Sleep 2s
Type "go vet ./cmd/tell ./internal/ast ./internal/bytecode ./internal/compiler ./internal/diagnostic ./internal/lexer ./internal/optimizer ./internal/parser ./internal/pipeline ./internal/semantic ./internal/types"
Enter
Sleep 2s
Type "cd .. && ./releases/tell-linux-amd64 test examples"
Enter
Sleep 2s
