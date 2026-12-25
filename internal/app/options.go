package app

import (
	"fmt"
	"strings"
)

type globalOptions struct {
	configPath string
	format     string
	help       bool
	version    bool
}

type parsedOptions struct {
	positionals []string
	values      map[string]string
	bools       map[string]bool
}

func extractGlobalOptions(args []string) ([]string, globalOptions, error) {
	opts := globalOptions{format: "text"}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--help" || arg == "-h":
			opts.help = true
		case arg == "--version":
			opts.version = true
		case arg == "--json":
			opts.format = "json"
		case arg == "--format" || strings.HasPrefix(arg, "--format="):
			value, last, err := optionValue(args, i)
			if err != nil {
				return nil, opts, err
			}
			opts.format, i = value, last
		case arg == "--config" || strings.HasPrefix(arg, "--config="):
			value, last, err := optionValue(args, i)
			if err != nil {
				return nil, opts, err
			}
			opts.configPath, i = value, last
		default:
			out = append(out, arg)
		}
	}
	switch opts.format {
	case "text", "json":
	default:
		return nil, opts, fmt.Errorf("unsupported format %q", opts.format)
	}
	return out, opts, nil
}

func parseOptions(args []string, boolNames map[string]bool, valueNames map[string]bool) (parsedOptions, error) {
	parsed := parsedOptions{
		values: map[string]string{},
		bools:  map[string]bool{},
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") || arg == "--" {
			if arg == "--" {
				parsed.positionals = append(parsed.positionals, args[i+1:]...)
				break
			}
			parsed.positionals = append(parsed.positionals, arg)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		if boolNames[name] {
			if hasValue {
				switch value {
				case "true", "1", "yes":
					parsed.bools[name] = true
				case "false", "0", "no":
					parsed.bools[name] = false
				default:
					return parsedOptions{}, fmt.Errorf("--%s expects a boolean value", name)
				}
			} else {
				parsed.bools[name] = true
			}
			continue
		}
		if !valueNames[name] {
			return parsedOptions{}, fmt.Errorf("unknown option --%s", name)
		}
		value, last, err := optionValue(args, i)
		if err != nil {
			return parsedOptions{}, err
		}
		parsed.values[name], i = value, last
	}
	return parsed, nil
}

// optionValue returns the value of the option at args[i], and the index of the argument that holds it.
// A blank value is an error. It comes from an empty shell variable, and a command that ignored it would
// do something else than asked, such as export every conversation.
func optionValue(args []string, i int) (string, int, error) {
	option, value, hasValue := strings.Cut(args[i], "=")
	if !hasValue && i+1 < len(args) {
		i++
		value = args[i]
	}
	if strings.TrimSpace(value) == "" {
		return "", i, fmt.Errorf("%s requires a value", option)
	}
	return value, i, nil
}

func boolSet(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}

func valueSet(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}
