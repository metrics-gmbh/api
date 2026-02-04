// Copyright 2025 David Gee <me@dave.dev>
// SPDX-License-Identifier: Apache-2.0

package metrics_gmbh

import (
	"encoding/json"
	"errors"

	"github.com/nats-io/nats.go"
	log "github.com/sirupsen/logrus"
)

type AccountVal struct {
	UUID         string   `json:"account"`     // Account UUID
	Email        string   `json:"email"`       // Account email address
	PasswordHash string   `json:"password"`    // Account password hash
	SignUpDate   string   `json:"signup_date"` // Account creation date
	SubEnd       string   `json:"sub_end"`     // Subscription end date
	Domains      []string `json:"domains"`     // list of domains currently configured
	MaxDomains   int      `json:"max_domains"` // maximum number of domains allowed
	Hits         int      `json:"hits"`        // total hits for this billing period
	MaxHits      int      `json:"max_hits"`    // maximum hits allowed for this billing period
}

func IncrementAccountHits(nc *nats.Conn, account, bucketName string) error {
	js, err := nc.JetStream()
	if err != nil {
		return err
	}

	keyvalue, err := js.KeyValue(bucketName)
	if err != nil {
		return err
	}

	val, err := keyvalue.Get(account)
	if err != nil {
		if err != nats.ErrKeyNotFound {
			return err
		} else {
			return errors.New("account not found")
		}
	}

	var a AccountVal
	if err := json.Unmarshal(val.Value(), &a); err != nil {
		log.Error("Error unmarshalling account data: ", err)
		return err
	}

	if a.Hits >= a.MaxHits {
		return errors.New("maximum hits reached for this month")
	}

	a.Hits++
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}

	_, err = keyvalue.Put(account, data)
	if err != nil {
		return err
	}

	return nil
}
