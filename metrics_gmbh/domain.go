// Copyright 2025 David Gee <me@dave.dev>
// SPDX-License-Identifier: Apache-2.0

package metrics_gmbh

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	log "github.com/sirupsen/logrus"
)

func ExtractDomain(input string) (string, error) {
	// If the input does not have a scheme (http or https), prepend http:// to make it a valid URL
	if !strings.HasPrefix(input, "http://") && !strings.HasPrefix(input, "https://") {
		input = "http://" + input
	}

	// Parse the URL
	parsedUrl, err := url.Parse(input)
	if err != nil {
		return "", fmt.Errorf("invalid input: %v", err)
	}

	// Extract the host from the parsed URL
	host := parsedUrl.Host

	// If the host contains a port, remove it
	if strings.Contains(host, ":") {
		host = strings.Split(host, ":")[0]
	}

	// Validate if the extracted host is a valid domain
	domainPattern := regexp.MustCompile(`^([a-zA-Z0-9-]+\.)+[a-zA-Z]{2,}$`)
	if !domainPattern.MatchString(host) {
		return "", fmt.Errorf("invalid domain extracted: %s", host)
	}

	return host, nil
}

type DomainVal struct {
	Domain  string `json:"domain"`
	Account string `json:"account"`
	Hits    int64  `json:"hits"`
}

func GetMetricsDomainAccount(nc *nats.Conn, domain, bucketName string) (string, error) {
	js, err := nc.JetStream()
	if err != nil {
		return "", err
	}

	keyvalue, err := js.KeyValue(bucketName)
	if err != nil {
		return "", err
	}

	val, err := keyvalue.Get(domain)
	if err != nil {
		if err == nats.ErrKeyNotFound {
			return "", nil
		} else if err == nats.ErrInvalidKey {
			return "", nil
		} else {
			return "", err
		}
	}

	if val == nil {
		return "", nil
	} else if val.Value() == nil {
		return "", nil
	}

	var a DomainVal
	if err := json.Unmarshal(val.Value(), &a); err != nil {
		log.Error("Error unmarshalling domain data: ", err)
		return "", err
	}

	if a.Domain == "" {
		return "", nil
	}

	if a.Account == "" {
		return "", nil
	}

	return a.Account, nil
}

func IncrementDomainHits(nc *nats.Conn, domain, account, bucketName string) error {
	js, err := nc.JetStream()
	if err != nil {
		return err
	}

	keyvalue, err := js.KeyValue(bucketName)
	if err != nil {
		return err
	}

	val, err := keyvalue.Get(domain)
	if err != nil {
		if err != nats.ErrKeyNotFound {
			return err
		} else {
			return errors.New("domain not found")
		}
	}

	var a DomainVal
	if err := json.Unmarshal(val.Value(), &a); err != nil {
		log.Error("Error unmarshalling account data: ", err)
		return err
	}

	if a.Account != account {
		return errors.New("account mismatch")
	}

	a.Hits++

	if a.Domain == "" {
		a.Domain = domain
	}

	data, err := json.Marshal(a)
	if err != nil {
		return err
	}

	_, err = keyvalue.Put(domain, data)
	if err != nil {
		return err
	}

	return nil
}

func IncrementDomainHits93Day(nc *nats.Conn, domain, account, bucketName string) error {
	// key pattern: `dd.mm.yy.url`
	twodigitday := time.Now().Format("02")
	twodigitmonth := time.Now().Format("01")
	twodigityear := time.Now().Format("06")
	keyName93day := fmt.Sprintf("%s.%s.%s.%s", twodigitday, twodigitmonth, twodigityear, domain)

	js, err := nc.JetStream()
	if err != nil {
		return err
	}

	keyvalue, err := js.KeyValue(bucketName)
	if err != nil {
		return err
	}

	// get the 93day key formatted as `dd.mm.yy.url`
	val, err := keyvalue.Get(keyName93day)
	if err != nil {
		if err != nats.ErrKeyNotFound {
			return err
		}
	}

	if err == nil {
		// happy path
		var a DomainVal
		if err := json.Unmarshal(val.Value(), &a); err != nil {
			log.Error("Error unmarshalling account data: ", err)
			return err
		}

		if a.Account != account {
			return errors.New("account mismatch")
		}

		a.Hits++

		if a.Domain == "" {
			a.Domain = domain
		}

		data, err := json.Marshal(a)
		if err != nil {
			return err
		}

		_, err = keyvalue.Put(keyName93day, data)
		if err != nil {
			return err
		}
	} else if err == nats.ErrKeyNotFound {
		// create the new key and bump the hit++
		var a DomainVal
		a.Account = account
		a.Domain = domain
		a.Hits = 1

		data, err := json.Marshal(a)
		if err != nil {
			return err
		}

		_, err = keyvalue.Put(keyName93day, data)
		if err != nil {
			return err
		}
	}

	return nil
}
