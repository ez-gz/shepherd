Output docs/demo/shepherd.gif
Set Shell "bash"
Set FontSize 18
Set Width 1600
Set Height 760
Set Theme "Catppuccin Mocha"
Set TypingSpeed 45ms
Set Framerate 12
Hide
Type `export HOME=/tmp/shepherd-demo-home SHEPHERD_HOME=/tmp/shepherd-demo-home SHEPHERD_TMUX_SOCKET=demo PS1='$ '; export PATH=/tmp/shepherd-demo-bin-dir:$PATH; cd /tmp/shepherd-demo-project; clear`
Enter
Sleep 1s
Show
Type `shepherd list`
Enter
Sleep 3s
Type `shepherd`
Enter
Sleep 4s
Up
Sleep 2s
Type `echo 'Looks lovely!'`
Enter
Sleep 3s
Space
Tab
Tab
Type `Sketch the welcome page`
Sleep 2s
Enter
Sleep 5s
Ctrl+C
Sleep 1s
Type `shepherd list`
Enter
Sleep 3s
Type `shepherd peek "$DEMO_ID"`
Enter
Sleep 3s
Type `shepherd send "$DEMO_ID" "echo Ready to grow!"`
Enter
Sleep 3s
Type `shepherd peek "$DEMO_ID"`
Enter
Sleep 3s
