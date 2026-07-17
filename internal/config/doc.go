// Package config loads the optional configuration file and supplies defaults
// (model A/B roles, budget, journal tracking). The config lives at
// .vestigium/config.yaml in the repository root and is fully optional: absent
// config yields working defaults, and a partial config overrides only the keys
// it names. User-facing failures are returned as *output.CodedError so the exit
// codes stay defined in one place.
package config
