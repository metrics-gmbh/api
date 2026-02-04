// Copyright 2025 David Gee <me@dave.dev>
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"reflect"

	"github.com/BurntSushi/toml"
	log "github.com/sirupsen/logrus"
)

type ConfigData struct {
	Port     string `env:"PORT" toml:"port"`
	ServerID string `env:"SERVERID" toml:"server_id"`
	LogLevel string `env:"LOGLEVEL" toml:"log_level"`

	// NATS configuration
	NATSUrl  string `env:"NATSURL" toml:"nats_url"`
	NATSJWT  string `env:"NATSJWT" toml:"nats_jwt"`
	NATSSeed string `env:"NATSSEED" toml:"nats_seed"`

	// IP geolocation database
	IPInfoFile string `env:"IPINFOFILE" toml:"ipinfo_file"`

	// NATS KV buckets
	AccountBucket      string `env:"ACCOUNTBUCKET" toml:"account_bucket"`
	DomainBucket       string `env:"DOMAINBUCKET" toml:"domain_bucket"`
	DomainBucket93days string `env:"DOMAINBUCKET93DAYS" toml:"domain_bucket_93days"`
}

// Get loads the toml file contents
func (c *ConfigData) Get(name string) error {
	_, err := toml.DecodeFile(name, &c)

	if err != nil {
		return err
	}

	// Iterate over each key and dump if there's an issue.
	// This is needed, because config problems happen all the.damn.time.
	rvalues := reflect.ValueOf(*c)

	configCheck := true

	log.Info("Checking config")
	for i := 0; i < rvalues.NumField(); i++ {
		if rvalues.Field(i).String() == "" {
			fmt.Println("Config file entry issue: " + rvalues.Type().Field(i).Name)
			configCheck = false
		}
	}

	if !configCheck {
		log.Error("Config issue detected. Exiting...")
		os.Exit(0)
	}

	log.Info("Config OK")

	return nil
}

// IsEmpty checks if the config is empty and returns true if it is and false if not
func (c *ConfigData) IsEmpty() bool {
	rvalues := reflect.ValueOf(*c)

	for i := 0; i < rvalues.NumField(); i++ {
		if rvalues.Field(i).String() != "" {
			return false
		}
	}

	return true
}
