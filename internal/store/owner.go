package store

import (
	"database/sql"
	"strings"
)

type Owner struct {
	Name       string `json:"name"`
	Email      string `json:"email"`
	Phone      string `json:"phone"`
	Address    string `json:"address"`
	City       string `json:"city"`
	Region     string `json:"region"`
	PostalCode string `json:"postalCode"`
	Country    string `json:"country"`
	Timezone   string `json:"timezone"`

	HomeZip string `json:"homeZip"`

	Notes     string `json:"notes"`
	UpdatedAt string `json:"updatedAt"`
}

type OwnerUpdate struct {
	Name       *string `json:"name"`
	Email      *string `json:"email"`
	Phone      *string `json:"phone"`
	Address    *string `json:"address"`
	City       *string `json:"city"`
	Region     *string `json:"region"`
	PostalCode *string `json:"postalCode"`
	Country    *string `json:"country"`
	Timezone   *string `json:"timezone"`
	HomeZip    *string `json:"homeZip"`
	Notes      *string `json:"notes"`
}

type ownerField struct {
	Name   string
	Label  string
	Column string
	Value  func(*Owner) *string
	Given  func(*OwnerUpdate) *string
}

var OwnerFields = []ownerField{
	{"name", "name", "name", func(o *Owner) *string { return &o.Name }, func(u *OwnerUpdate) *string { return u.Name }},
	{"email", "email", "email", func(o *Owner) *string { return &o.Email }, func(u *OwnerUpdate) *string { return u.Email }},
	{"phone", "phone", "phone", func(o *Owner) *string { return &o.Phone }, func(u *OwnerUpdate) *string { return u.Phone }},
	{"address", "address", "address", func(o *Owner) *string { return &o.Address }, func(u *OwnerUpdate) *string { return u.Address }},
	{"city", "city", "city", func(o *Owner) *string { return &o.City }, func(u *OwnerUpdate) *string { return u.City }},
	{"region", "region", "region", func(o *Owner) *string { return &o.Region }, func(u *OwnerUpdate) *string { return u.Region }},
	{"postalCode", "postal code", "postal_code", func(o *Owner) *string { return &o.PostalCode }, func(u *OwnerUpdate) *string { return u.PostalCode }},
	{"country", "country", "country", func(o *Owner) *string { return &o.Country }, func(u *OwnerUpdate) *string { return u.Country }},
	{"timezone", "timezone", "timezone", func(o *Owner) *string { return &o.Timezone }, func(u *OwnerUpdate) *string { return u.Timezone }},
	{"homeZip", "home ZIP", "home_zip", func(o *Owner) *string { return &o.HomeZip }, func(u *OwnerUpdate) *string { return u.HomeZip }},
	{"notes", "notes", "notes", func(o *Owner) *string { return &o.Notes }, func(u *OwnerUpdate) *string { return u.Notes }},
}

func IsOwnerField(name string) bool {
	name = strings.TrimSpace(name)
	for _, field := range OwnerFields {
		if field.Name == name {
			return true
		}
	}
	return false
}

func (o Owner) Set() bool {
	for _, field := range OwnerFields {
		if strings.TrimSpace(*field.Value(&o)) != "" {
			return true
		}
	}
	return false
}

func (s *Store) GetOwner() (Owner, error) {
	columns := make([]string, 0, len(OwnerFields))
	for _, field := range OwnerFields {
		columns = append(columns, field.Column)
	}
	var owner Owner
	targets := make([]any, 0, len(OwnerFields)+1)
	for _, field := range OwnerFields {
		targets = append(targets, field.Value(&owner))
	}
	targets = append(targets, &owner.UpdatedAt)
	err := s.q.QueryRow("SELECT " + strings.Join(columns, ", ") +
		", updated_at FROM owner WHERE id = 1").Scan(targets...)
	if err == sql.ErrNoRows {
		return Owner{}, nil
	}
	return owner, err
}

func (s *Store) UpdateOwner(update OwnerUpdate) (Owner, []string, error) {
	owner, err := s.GetOwner()
	if err != nil {
		return Owner{}, nil, err
	}
	changed := []string{}
	for _, field := range OwnerFields {
		given := field.Given(&update)
		if given == nil {
			continue
		}
		value := strings.TrimSpace(*given)
		target := field.Value(&owner)
		if *target == value {
			continue
		}
		*target = value
		changed = append(changed, field.Name)
	}
	if len(changed) == 0 {
		return owner, changed, nil
	}
	owner.UpdatedAt = now()

	columns := make([]string, 0, len(OwnerFields)+2)
	holes := make([]string, 0, len(OwnerFields)+2)
	values := make([]any, 0, len(OwnerFields)+2)
	columns = append(columns, "id")
	holes = append(holes, "1")
	for _, field := range OwnerFields {
		columns = append(columns, field.Column)
		holes = append(holes, "?")
		values = append(values, *field.Value(&owner))
	}
	columns = append(columns, "updated_at")
	holes = append(holes, "?")
	values = append(values, owner.UpdatedAt)

	sets := make([]string, 0, len(columns))
	for _, column := range columns[1:] {
		sets = append(sets, column+" = excluded."+column)
	}
	_, err = s.q.Exec("INSERT INTO owner ("+strings.Join(columns, ", ")+
		") VALUES ("+strings.Join(holes, ", ")+") ON CONFLICT (id) DO UPDATE SET "+
		strings.Join(sets, ", "), values...)
	if err != nil {
		return Owner{}, nil, err
	}

	_ = s.syncOwnerDocument(owner)
	return owner, changed, nil
}
