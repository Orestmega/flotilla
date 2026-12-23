package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

func (p *people) invite(by *client.Client, role string) (token string) {
	p.t.Helper()
	var resp struct{ Token string }
	p.must(p.post(by, "/api/auth/invites", map[string]string{"role": role}, &resp))
	return resp.Token
}

func (p *people) join(token, name string) error {
	return p.post(client.New(p.base), "/api/auth/join", map[string]string{"token": token, "username": name, "password": testPassword}, nil)
}

// invites returns how many links the list of invites shows.
func (p *people) invites() int {
	p.t.Helper()
	var list struct{ Items []any }
	p.must(p.system.Do(context.Background(), http.MethodGet, "/api/auth/invites", nil, &list))
	return len(list.Items)
}

// An admin could make a link for themselves and come back with it after
// somebody took their access away.
func TestInviteEndsWithTheRightsOfItsCreator(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(p *people) error{
		"account deleted": func(p *people) error {
			return p.system.Do(ctx, http.MethodDelete, "/api/auth/users/anna", nil, nil)
		},
		"account turned off": func(p *people) error {
			return p.system.Do(ctx, http.MethodPut, "/api/auth/users/anna", map[string]bool{"disabled": true}, nil)
		},
		"role taken away": func(p *people) error {
			return p.system.Delete(ctx, "rolebindings", "user-anna-cluster-admin", false)
		},
	}
	for name, remove := range cases {
		t.Run(name, func(t *testing.T) {
			p := newPeople(t)
			p.add("boss", api.RoleClusterAdmin, "")
			link := p.invite(p.add("anna", api.RoleClusterAdmin, ""), api.RoleClusterAdmin)
			p.must(remove(p))
			lookup := client.New(p.base).Do(ctx, http.MethodGet, "/api/auth/invites/lookup?token="+link, nil, nil)
			if code := p.code(lookup); code != http.StatusGone {
				t.Errorf("lookup: got %d, want 410", code)
			}
			if code := p.code(p.join(link, "anna2")); code != http.StatusGone {
				t.Errorf("join: got %d, want 410", code)
			}
			if n := p.invites(); n != 0 {
				t.Errorf("the list still shows %d links", n)
			}
		})
	}

	t.Run("a new account with the same name", func(t *testing.T) {
		p := newPeople(t)
		p.add("boss", api.RoleClusterAdmin, "")
		link := p.invite(p.add("anna", api.RoleClusterAdmin, ""), api.RoleClusterAdmin)
		p.must(p.system.Do(ctx, http.MethodDelete, "/api/auth/users/anna", nil, nil))
		p.add("anna", api.RoleClusterAdmin, "")
		if code := p.code(p.join(link, "anna2")); code != http.StatusGone {
			t.Errorf("join: got %d, want 410", code)
		}
	})

	t.Run("nothing changed", func(t *testing.T) {
		p := newPeople(t)
		p.must(p.join(p.invite(p.add("anna", api.RoleClusterAdmin, ""), api.RoleView), "guest1"))
		p.must(p.join(p.invite(p.system, api.RoleClusterAdmin), "guest2")) // flotilla create invite
	})
}

// People who join choose their name. If they could take one that somebody
// gave roles to before the account existed, they would get those as well.
func TestInviteDoesNotGiveTheRolesOfAnotherName(t *testing.T) {
	p := newPeople(t)
	p.bind("newcomer", api.RoleClusterAdmin, "")
	link := p.invite(p.system, api.RoleView)
	if code := p.code(p.join(link, "newcomer")); code != http.StatusConflict {
		t.Errorf("join: got %d, want 409", code)
	}
	p.must(p.join(link, "somebody")) // the link was not used up
}
