# VED.  A visual version of ed.

This is possibly the silliest text editor to come out in the last few years.  It's vibecoded, but it's also good enough that it's my daily driver for text editing tasks.

It handles most of `ed`'s command set, with a few small-ish additions. [USAGE.md](USAGE.md) is a beginner tutorial.

Configuring is done by putting editor commands which run at startup into `~/.ved/startup`, much like how `.bashrc` works.

Themes are loaded from `~/.ved/themes.json` and set using ":set theme=*theme-name*".

## Building
Ved requires Go, so make sure you have that.
Build with `go build`, then copy `ved` somewhere on your path.
