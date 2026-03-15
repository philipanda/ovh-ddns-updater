package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type AppConfiguration struct {
	PublicIPServiceURL   string `json:"publicIPServiceURL"`
	CachedIPAddressFile  string `json:"cachedIPAddressFile"`
	DNSUpdateBaseURL     string `json:"dnsUpdateBaseURL"`
	CheckInterval        string `json:"checkInterval"`
	InitialRetryDelay    string `json:"initialRetryDelay"`
	HTTPRequestTimeout   string `json:"httpRequestTimeout"`
	MaximumRetryAttempts int    `json:"maximumRetryAttempts"`
}

type RuntimeConfiguration struct {
	PublicIPServiceURL   string
	CachedIPAddressFile  string
	DNSUpdateBaseURL     string
	CheckInterval        time.Duration
	InitialRetryDelay    time.Duration
	HTTPRequestTimeout   time.Duration
	MaximumRetryAttempts int
}

type HostConfiguration struct {
	Hostnames []string `json:"hostnames"`
}

type AuthenticationConfiguration struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func loadJSONConfiguration(filePath string, target interface{}) error {
	fileContents, readError := os.ReadFile(filePath)
	if readError != nil {
		return readError
	}
	return json.Unmarshal(fileContents, target)
}

func convertToRuntimeConfiguration(
	config AppConfiguration,
) (RuntimeConfiguration, error) {
	checkInterval, err := time.ParseDuration(config.CheckInterval)
	if err != nil {
		return RuntimeConfiguration{}, err
	}
	retryDelay, err := time.ParseDuration(config.InitialRetryDelay)
	if err != nil {
		return RuntimeConfiguration{}, err
	}
	httpTimeout, err := time.ParseDuration(config.HTTPRequestTimeout)
	if err != nil {
		return RuntimeConfiguration{}, err
	}
	runtimeConfig := RuntimeConfiguration{
		PublicIPServiceURL:   config.PublicIPServiceURL,
		CachedIPAddressFile:  config.CachedIPAddressFile,
		DNSUpdateBaseURL:     config.DNSUpdateBaseURL,
		CheckInterval:        checkInterval,
		InitialRetryDelay:    retryDelay,
		HTTPRequestTimeout:   httpTimeout,
		MaximumRetryAttempts: config.MaximumRetryAttempts,
	}
	return runtimeConfig, nil
}

func discoverPublicIPAddress(config RuntimeConfiguration) (string, error) {
	httpClient := http.Client{
		Timeout: config.HTTPRequestTimeout,
	}
	httpResponse, requestError := httpClient.Get(config.PublicIPServiceURL)
	if requestError != nil {
		return "", requestError
	}
	defer httpResponse.Body.Close()
	responseBody, readError := io.ReadAll(httpResponse.Body)
	if readError != nil {
		return "", readError
	}
	return strings.TrimSpace(string(responseBody)), nil
}

func readCachedIPAddress(config RuntimeConfiguration) string {
	fileContents, readError := os.ReadFile(config.CachedIPAddressFile)
	if readError != nil {
		return ""
	}
	return strings.TrimSpace(string(fileContents))
}

func writeCachedIPAddress(ipAddress string, config RuntimeConfiguration) {
	_ = os.WriteFile(config.CachedIPAddressFile, []byte(ipAddress), 0644)
}

func performDNSUpdate(
	hostname string,
	ipAddress string,
	auth AuthenticationConfiguration,
	config RuntimeConfiguration,
) error {
	updateURL := fmt.Sprintf(
		"%s?system=dyndns&hostname=%s&myip=%s",
		config.DNSUpdateBaseURL,
		hostname,
		ipAddress,
	)
	httpRequest, creationError := http.NewRequest(
		http.MethodGet,
		updateURL,
		nil,
	)
	if creationError != nil {
		return creationError
	}
	httpRequest.SetBasicAuth(auth.Username, auth.Password)
	httpClient := http.Client{
		Timeout: config.HTTPRequestTimeout,
	}
	httpResponse, requestError := httpClient.Do(httpRequest)
	if requestError != nil {
		return requestError
	}
	defer httpResponse.Body.Close()
	responseBody, _ := io.ReadAll(httpResponse.Body)
	fmt.Printf(
		"Hostname %s update response: %s\n",
		hostname,
		strings.TrimSpace(string(responseBody)),
	)
	return nil
}

func updateWithRetry(
	hostname string,
	ipAddress string,
	auth AuthenticationConfiguration,
	config RuntimeConfiguration,
) {
	retryDelay := config.InitialRetryDelay
	for attempt := 1; attempt <= config.MaximumRetryAttempts; attempt++ {
		updateError := performDNSUpdate(hostname, ipAddress, auth, config)
		if updateError == nil {
			return
		}
		fmt.Printf(
			"Update failed for %s (attempt %d): %v\n",
			hostname,
			attempt,
			updateError,
		)
		if attempt < config.MaximumRetryAttempts {
			fmt.Printf(
				"Retrying %s in %s\n",
				hostname,
				retryDelay,
			)
			time.Sleep(retryDelay)
			retryDelay *= 2
		}
	}
	fmt.Println("Giving up on hostname:", hostname)
}

func updateAllHostnamesConcurrently(
	hostConfiguration HostConfiguration,
	auth AuthenticationConfiguration,
	ipAddress string,
	config RuntimeConfiguration,
) {
	var waitGroup sync.WaitGroup
	for _, hostname := range hostConfiguration.Hostnames {
		waitGroup.Add(1)
		go func(hostname string) {
			defer waitGroup.Done()
			updateWithRetry(
				hostname,
				ipAddress,
				auth,
				config,
			)
		}(hostname)
	}
	waitGroup.Wait()
}

func runUpdateLoop(
	hostConfiguration HostConfiguration,
	auth AuthenticationConfiguration,
	config RuntimeConfiguration,
) {

	for {
		publicIPAddress, discoverError := discoverPublicIPAddress(config)
		if discoverError != nil {
			fmt.Println("Failed to discover public IP:", discoverError)
			time.Sleep(config.CheckInterval)
			continue
		}
		cachedIPAddress := readCachedIPAddress(config)
		if cachedIPAddress == publicIPAddress {
			fmt.Println("Public IP unchanged:", publicIPAddress)
		} else {
			fmt.Println("New public IP detected:", publicIPAddress)
			updateAllHostnamesConcurrently(
				hostConfiguration,
				auth,
				publicIPAddress,
				config,
			)
			writeCachedIPAddress(publicIPAddress, config)
		}
		time.Sleep(config.CheckInterval)
	}
}

func main() {

	var hostConfiguration HostConfiguration
	var authenticationConfiguration AuthenticationConfiguration
	var appConfiguration AppConfiguration
	if err := loadJSONConfiguration("data/hosts.json", &hostConfiguration); err != nil {
		panic(err)
	}
	if err := loadJSONConfiguration("data/auth.json", &authenticationConfiguration); err != nil {
		panic(err)
	}
	if err := loadJSONConfiguration(
		"data/config.json",
		&appConfiguration,
	); err != nil {
		panic(err)
	}
	runtimeConfiguration, err := convertToRuntimeConfiguration(appConfiguration)
	if err != nil {
		panic(err)
	}
	runUpdateLoop(
		hostConfiguration,
		authenticationConfiguration,
		runtimeConfiguration,
	)
}
