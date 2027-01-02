package main

import (
	"fmt"
	"io"

	"github.com/spf13/pflag"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/settings"
)

// place is where this HIDI keeps its files, and what it found there.
type place struct {
	// paths is empty when there is no directory to use.
	paths settings.Paths
	// managed says that the directory is HIDI's own, so that the profiles
	// in it are all there are.
	managed bool
	// profiles is the directory the profiles are read from; empty for
	// the built-in ones only.
	profiles string
	settings settings.Settings
	// settingsFile is the file the settings were read from; empty when
	// they are the defaults for lack of a directory.
	settingsFile string
	// notes are things to tell the user, and problems things that are
	// wrong, in the order found.
	notes, problems []string
}

// placeFlags adds the options that say where HIDI's files are.
func placeFlags(fs *pflag.FlagSet) (root, profiles *string) {
	root = configFlag(fs)
	profiles = fs.String("profiles", "", "read profiles from this `directory` in addition to the built-in ones")
	return root, profiles
}

// configFlag adds the option that names HIDI's directory, alone, for a
// command that reads no profiles of its own.
func configFlag(fs *pflag.FlagSet) *string {
	dir, err := settings.DefaultRoot()
	if err != nil {
		dir = "" // no home directory: what HIDI comes with only
	}
	return fs.String("config", dir, "configuration `directory` with settings and profiles; empty uses built-in defaults only")
}

// findPlace reads HIDI's directory. With prepare it also makes the
// directory ready: fills it on the first start and brings unchanged
// built-in profiles up to date.
func findPlace(root, profiles string, prepare bool) place {
	pl := place{settings: settings.Default(), profiles: profiles}
	if root == "" {
		return pl
	}
	pl.paths = settings.PathsIn(root)
	unwritten := false // the directory could not be made ready
	if prepare {
		files, err := config.BuiltinFiles()
		if err != nil {
			pl.problems = append(pl.problems, fmt.Sprintf("failed to read built-in profiles: %v", err))
			return pl
		}
		report, err := settings.Prepare(pl.paths, files)
		unwritten = err != nil
		switch {
		case unwritten && report.Managed:
			pl.problems = append(pl.problems, fmt.Sprintf("failed to prepare %s; using built-in factory profiles: %v", root, err))
		case unwritten:
			pl.problems = append(pl.problems, fmt.Sprintf("failed to prepare %s; using built-in defaults: %v", root, err))
		case report.Unrecognised != "":
			pl.problems = append(pl.problems, fmt.Sprintf("%s is not a HIDI 2 directory (%s); using built-in defaults. Move it or specify another directory with --config", root, report.Unrecognised))
		case report.Created:
			pl.notes = append(pl.notes, fmt.Sprintf("first start: created settings and profiles in %s", root))
		}
		for _, file := range report.Updated {
			pl.notes = append(pl.notes, "factory profile updated: "+file)
		}
		for _, file := range report.Removed {
			pl.notes = append(pl.notes, "obsolete factory profile removed: "+file)
		}
		for _, aside := range report.MovedAside {
			pl.problems = append(pl.problems, fmt.Sprintf("%s contained unrecognised files (%s); moved to %s and recreated", aside.From, aside.Why, aside.To))
		}
		if !report.Created {
			for _, file := range report.Written {
				pl.notes = append(pl.notes, "factory profile added: "+file)
			}
		}
		pl.managed = report.Managed
	} else {
		pl.managed = settings.Managed(pl.paths)
	}
	if !pl.managed {
		return pl
	}
	s, err := settings.Load(pl.paths.Settings)
	if err != nil {
		pl.problems = append(pl.problems, fmt.Sprintf("%s is invalid; using default settings:\n%v", pl.paths.Settings, err))
	}
	pl.settings = s
	pl.settingsFile = pl.paths.Settings
	if pl.profiles == "" {
		pl.profiles = pl.paths.Profiles
		if unwritten {
			// The factory profiles inside HIDI, and the user's beside them.
			pl.managed, pl.profiles = false, pl.paths.User
		}
	} else {
		pl.managed = false // profiles from elsewhere go beside the built-in ones
	}
	return pl
}

// load reads the profiles to use: all but those of the user's that are
// turned off.
func (pl place) load() ([]*config.Profile, []config.Problem, error) {
	profiles, problems, err := pl.loadAll()
	return config.Enabled(profiles), problems, err
}

// loadAll reads the profiles: those of HIDI's own directory alone, or the
// built-in ones with those of the directory named beside them.
func (pl place) loadAll() ([]*config.Profile, []config.Problem, error) {
	if pl.managed {
		profiles, problems := config.LoadKinds(pl.paths.Factory, pl.paths.User)
		return profiles, problems, nil
	}
	return config.Load(pl.profiles)
}

// tell writes the notes and problems for a command that has no log.
func (pl place) tell(w io.Writer, command string) {
	for _, problem := range pl.problems {
		fmt.Fprintf(w, "hidi %s: %s\n", command, problem)
	}
}

// cmdConfig shows where HIDI keeps its files.
func cmdConfig(args []string, stdout, stderr io.Writer) int {
	fs := pflag.NewFlagSet("config", pflag.ContinueOnError)
	root, profiles := placeFlags(fs)
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	pl := findPlace(*root, *profiles, false)
	if pl.paths.Root == "" {
		fmt.Fprintln(stdout, "No configuration directory; using built-in defaults.")
		return 0
	}
	fmt.Fprintf(stdout, "Configuration     %s\n", pl.paths.Root)
	fmt.Fprintf(stdout, "Settings          %s\n", pl.paths.Settings)
	fmt.Fprintf(stdout, "Profiles          %s\n", pl.paths.Profiles)
	fmt.Fprintf(stdout, "State             %s\n", pl.paths.State)
	switch {
	case pl.managed:
		fmt.Fprintln(stdout, "\nConfiguration directory is active.")
	case settings.Managed(pl.paths):
		fmt.Fprintf(stdout, "\nReading profiles from %s in addition to the built-in ones.\n", pl.profiles)
	default:
		fmt.Fprintln(stdout, "\nConfiguration directory is not initialised yet. It is created on first start.")
	}
	pl.tell(stderr, "config")
	if len(pl.problems) > 0 {
		return 1
	}
	return 0
}
