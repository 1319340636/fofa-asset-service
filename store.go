package main

import (
	"errors"
	"net/netip"
	"sort"
	"sync"
	"time"
)

type Asset struct {
	ID        int64  `json:"id"`
	IP        string `json:"ip"`
	Port      int    `json:"port"`
	Service   string `json:"service"`
	CreatedAt string `json:"created_at"`
}

var errDuplicate = errors.New("asset already exists")

type Store struct {
	mu     sync.RWMutex
	nextID int64
	assets map[int64]Asset
	keys   map[netip.AddrPort]int64
}

func NewStore() *Store {
	return &Store{assets: make(map[int64]Asset), keys: make(map[netip.AddrPort]int64)}
}

// Create receives an already validated, normalized address and port.
func (s *Store) Create(ip netip.Addr, port int, service string) (Asset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := netip.AddrPortFrom(ip, uint16(port))
	if _, exists := s.keys[key]; exists {
		return Asset{}, errDuplicate
	}
	s.nextID++
	a := Asset{ID: s.nextID, IP: ip.String(), Port: port, Service: service, CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	s.assets[a.ID] = a
	s.keys[key] = a.ID
	return a, nil
}

func (s *Store) List() []Asset {
	s.mu.RLock()
	assets := make([]Asset, 0, len(s.assets))
	for _, asset := range s.assets {
		assets = append(assets, asset)
	}
	s.mu.RUnlock()
	sort.Slice(assets, func(i, j int) bool { return assets[i].ID < assets[j].ID })
	return assets
}

func (s *Store) Get(id int64) (Asset, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.assets[id]
	return a, ok
}

func (s *Store) Delete(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.assets[id]
	if !ok {
		return false
	}
	delete(s.assets, id)
	delete(s.keys, netip.AddrPortFrom(netip.MustParseAddr(a.IP), uint16(a.Port)))
	return true
}
