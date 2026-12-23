package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

// The dashboard lets admins take roles away, also their own. Without a last
// admin nobody could give a role to anybody, and the way back needs a
// terminal and a hand-written manifest.
func TestLastAdminKeepsTheRole(t *testing.T) {
	ctx := context.Background()
	const mine = "user-boss-cluster-admin"
	owner := func() *api.Role { return newRole("owner", []string{"*"}, "*") }
	cases := map[string]struct {
		prepare func(p *people)
		change  func(p *people, boss *client.Client) error
		want    int
	}{
		"delete the binding": {
			change: func(_ *people, boss *client.Client) error { return boss.Delete(ctx, "rolebindings", mine, false) },
			want:   http.StatusConflict,
		},
		"give the binding to somebody without an account": {
			change: func(_ *people, boss *client.Client) error {
				return boss.Update(ctx, "rolebindings", mine, newBinding(mine, api.RoleClusterAdmin, "", "nobody"), nil)
			},
			want: http.StatusConflict,
		},
		"limit the binding to a project": {
			change: func(_ *people, boss *client.Client) error {
				return boss.Update(ctx, "rolebindings", mine, newBinding(mine, api.RoleClusterAdmin, "shop", "boss"), nil)
			},
			want: http.StatusConflict,
		},
		"the other admin is turned off": {
			prepare: func(p *people) {
				p.add("second", api.RoleClusterAdmin, "")
				p.must(p.cp.auth.SetDisabled("second", true))
			},
			change: func(_ *people, boss *client.Client) error { return boss.Delete(ctx, "rolebindings", mine, false) },
			want:   http.StatusConflict,
		},
		"there is another admin": {
			prepare: func(p *people) { p.add("second", api.RoleClusterAdmin, "") },
			change:  func(_ *people, boss *client.Client) error { return boss.Delete(ctx, "rolebindings", mine, false) },
			want:    http.StatusOK,
		},
		"the last admin has a role of their own": {
			prepare: func(p *people) {
				p.must(p.system.Create(ctx, "roles", owner(), nil))
				p.bind("boss", "owner", "")
				p.must(p.system.Delete(ctx, "rolebindings", mine, false)) // fine: still an admin through "owner"
			},
			change: func(_ *people, boss *client.Client) error { return boss.Delete(ctx, "roles", "owner", false) },
			want:   http.StatusConflict,
		},
		"cut down that role": {
			prepare: func(p *people) {
				p.must(p.system.Create(ctx, "roles", owner(), nil))
				p.bind("boss", "owner", "")
				p.must(p.system.Delete(ctx, "rolebindings", mine, false))
			},
			change: func(_ *people, boss *client.Client) error {
				return boss.Update(ctx, "roles", "owner", newRole("owner", []string{"get"}, "pods"), nil)
			},
			want: http.StatusConflict,
		},
		"a role nobody needs": {
			prepare: func(p *people) { p.must(p.system.Create(ctx, "roles", owner(), nil)) },
			change:  func(_ *people, boss *client.Client) error { return boss.Delete(ctx, "roles", "owner", false) },
			want:    http.StatusOK,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := newPeople(t)
			boss := p.add("boss", api.RoleClusterAdmin, "")
			if c.prepare != nil {
				c.prepare(p)
			}
			if code := p.code(c.change(p, boss)); code != c.want {
				t.Errorf("got %d, want %d", code, c.want)
			}
			if c.want != http.StatusOK {
				p.must(boss.List(ctx, "rolebindings", client.ListOptions{}, nil))
			}
		})
	}
}
