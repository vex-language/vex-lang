package sumdb

import (
	"bufio"

	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Finds the content hash of version [version] of package [key] for a
// log that doesn't hold it yet, usually by downloading it.
type LookupFunc func(key, version string) (hash string, err error)

// A minimal checksum log server: it keeps every record in memory,
// appends each new one to a file, and signs a new tree head after each.
// It is the reference for the protocol in docs/design/checksum-log.md,
// and what tests run on loopback.
type Server struct {
	signer *Signer
	lookup LookupFunc
	file   *os.File

	mu      sync.Mutex
	records []string
	leaves  []Hash
	index   map[string]int64
	head    []byte
}

// Returns a server that signs with [signer] and asks [lookup] about
// versions it doesn't know. When [file] isn't empty, records are loaded
// from it and new ones appended to it.
func NewServer(signer *Signer, lookup LookupFunc, file string) (*Server, error) {
	s := &Server{signer: signer, lookup: lookup, index: map[string]int64{}}
	if file != "" {
		f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if err := s.append(sc.Text() + "\n"); err != nil {
				f.Close()
				return nil, fmt.Errorf("%s: %v", file, err)
			}
		}
		if err := sc.Err(); err != nil {
			f.Close()
			return nil, err
		}
		s.file = f
	}
	if err := s.sign(); err != nil {
		return nil, err
	}
	return s, nil
}

// Closes the file of records.
func (s *Server) Close() error {
	if s.file == nil {
		return nil
	}
	return s.file.Close()
}

// Adds [rec] to the tree in memory.
func (s *Server) append(rec string) error {
	key, version, _, err := parseRecord(rec)
	if err != nil {
		return err
	}
	id := key + "@" + version
	if _, ok := s.index[id]; ok {
		return fmt.Errorf("%s is already in the log", id)
	}
	s.index[id] = int64(len(s.records))
	s.records = append(s.records, rec)
	s.leaves = append(s.leaves, RecordHash([]byte(rec)))
	return nil
}

// Signs the tree as it is now.
func (s *Server) sign() error {
	t := Tree{Origin: s.signer.Name, Size: int64(len(s.leaves)), Root: TreeHash(s.leaves)}
	head, err := s.signer.Sign(t.Text())
	if err != nil {
		return err
	}
	s.head = head
	return nil
}

// Adds the record of version [version] of [key] with content hash
// [hash], returning its index; a version the log holds keeps its record.
func (s *Server) Add(key, version, hash string) (int64, error) {
	rec, err := FormatRecord(key, version, hash)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.index[key+"@"+version]; ok {
		return i, nil
	}
	if s.file != nil {
		if _, err := s.file.WriteString(rec); err != nil {
			return 0, err
		}
		if err := s.file.Sync(); err != nil {
			return 0, err
		}
	}
	if err := s.append(rec); err != nil {
		return 0, err
	}
	return int64(len(s.records)) - 1, s.sign()
}

// Serves the log's four requests: `/latest`, `/lookup?key=&version=`,
// `/proof/inclusion?index=&size=` and `/proof/consistency?old=&new=`.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// Every reply is plain text; browsers mustn't guess otherwise.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch r.URL.Path {
	case "/latest":
		s.mu.Lock()
		head := s.head
		s.mu.Unlock()
		w.Write(head)
	case "/lookup":
		s.serveLookup(w, q.Get("key"), q.Get("version"))
	case "/proof/inclusion":
		s.serveProof(w, q.Get("index"), q.Get("size"), InclusionProof)
	case "/proof/consistency":
		s.serveProof(w, q.Get("old"), q.Get("new"), ConsistencyProof)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveLookup(w http.ResponseWriter, key, version string) {
	if !validField(key) || !validField(version) {
		http.Error(w, "missing or malformed key or version", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	_, known := s.index[key+"@"+version]
	s.mu.Unlock()
	if !known {
		if s.lookup == nil {
			http.Error(w, "not found: "+key+" "+version, http.StatusNotFound)
			return
		}
		hash, err := s.lookup(key, version)
		if err != nil {
			http.Error(w, "not found: "+oneLine(err.Error()), http.StatusNotFound)
			return
		}
		if _, err := s.Add(key, version, hash); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	s.mu.Lock()
	i := s.index[key+"@"+version]
	body := strconv.FormatInt(i, 10) + "\n" + s.records[i] + string(s.head)
	s.mu.Unlock()
	w.Write([]byte(body))
}

func (s *Server) serveProof(w http.ResponseWriter, a, b string, proof func([]Hash, int64) ([]Hash, error)) {
	x, err1 := strconv.ParseInt(a, 10, 64)
	n, err2 := strconv.ParseInt(b, 10, 64)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err1 != nil || err2 != nil || n < 0 || n > int64(len(s.leaves)) {
		http.Error(w, "malformed or unknown tree size", http.StatusBadRequest)
		return
	}
	p, err := proof(s.leaves[:n], x)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Write([]byte(formatProof(p)))
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
