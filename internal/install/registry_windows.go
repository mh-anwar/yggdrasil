package install

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

type currentUser struct{}

func hkcu() Registry { return currentUser{} }

func (currentUser) Exists(key string) (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, k.Close()
}

func (currentUser) Create(key string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	return k.Close()
}

func (currentUser) Get(key string) (string, bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue("")
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (currentUser) Set(key, value string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue("", value)
}

func (currentUser) Delete(key string) error {
	return registry.DeleteKey(registry.CURRENT_USER, key)
}

func (currentUser) Empty(key string) (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	info, err := k.Stat()
	if err != nil {
		return false, err
	}
	return info.SubKeyCount == 0 && info.ValueCount == 0, nil
}
