package facade4sportius

import (
	"context"
	"errors"
	"reflect"
	"testing"

	sportius "github.com/sneat-co/sneat-ext-contracts/sportius"
)

type roleWorld struct {
	serviceFixture
	t    *testing.T
	team string
}

func newRoleWorld(t *testing.T) roleWorld {
	fixture := newServiceFixture()
	return roleWorld{serviceFixture: fixture, t: t, team: createTeam(t, fixture, "owner", "create", "Team", sportius.JoinPolicyOpen).Profile.SpaceID}
}

func (w roleWorld) join(user, requestID string, roles ...sportius.RoleID) []sportius.RoleID {
	w.t.Helper()
	response, err := w.service.JoinTeam(context.Background(), user, w.team, sportius.JoinTeamRequest{RequestID: requestID, RoleIDs: roles})
	if err != nil || response.Status != sportius.JoinStatusJoined {
		w.t.Fatalf("JoinTeam = %+v, %v", response, err)
	}
	return response.RoleIDs
}

func (w roleWorld) requests() []RoleRequest {
	w.t.Helper()
	requests, err := w.service.ListRoleRequests(context.Background(), "owner", sportius.SpaceKindTeam, w.team)
	if err != nil {
		w.t.Fatal(err)
	}
	return requests
}

func (w roleWorld) decide(actor string, request RoleRequest, approve bool) error {
	return ran(w.service.DecideRoleRequest(context.Background(), actor, sportius.SpaceKindTeam, w.team, RoleRequestDecision{
		ContactID: request.ContactID, RoleIDs: request.RoleIDs, Approve: approve,
	}))
}

func (w roleWorld) roles(user string) []sportius.RoleID {
	w.t.Helper()
	team, err := w.service.getTeamRecord(context.Background(), w.team)
	if err != nil {
		w.t.Fatal(err)
	}
	participant, _ := participantByUserID(team.Participants, user)
	if !reflect.DeepEqual(participant.RoleIDs, team.MemberUserRoles[user]) {
		w.t.Fatalf("participant roles %v differ from member roles %v", participant.RoleIDs, team.MemberUserRoles[user])
	}
	return participant.RoleIDs
}

func requireRoles(t *testing.T, got []sportius.RoleID, want ...sportius.RoleID) {
	t.Helper()
	if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Fatalf("roles = %v, want %v", got, want)
	}
}

func TestStaffRolesWaitForAnotherMember(t *testing.T) {
	w := newRoleWorld(t)
	requireRoles(t, w.join("member", "join", sportius.RolePlayer, sportius.RoleCoach), sportius.RolePlayer)
	requireRoles(t, w.roles("member"), sportius.RolePlayer)
	// An existing member cannot take a staff role either.
	requireRoles(t, w.join("member", "more", sportius.RoleAdministrator), sportius.RolePlayer)
	w.join("coach", "join")

	requests := w.requests()
	if len(requests) != 1 || requests[0].UserID != "member" || requests[0].DisplayName == "" {
		t.Fatalf("requests = %+v", requests)
	}
	requireRoles(t, requests[0].RoleIDs, sportius.RoleCoach, sportius.RoleAdministrator)

	if err := w.decide("member", requests[0], true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("own approval: %v", err)
	}
	if err := w.decide("outsider", requests[0], true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("outsider's approval: %v", err)
	}
	requireRoles(t, w.roles("member"), sportius.RolePlayer)

	// An ordinary member may approve.
	if err := w.decide("coach", requests[0], true); err != nil {
		t.Fatal(err)
	}
	requireRoles(t, w.roles("member"), sportius.RolePlayer, sportius.RoleCoach, sportius.RoleAdministrator)
	if len(w.requests()) != 0 {
		t.Fatalf("requests after approval = %+v", w.requests())
	}
	// Approved roles are the member's own, so choosing them again asks nothing.
	w.join("member", "again", sportius.RoleCoach)
	if len(w.requests()) != 0 {
		t.Fatalf("requests for held roles = %+v", w.requests())
	}
}

func TestRejectedRoleIsNotRequestedAgainByARepeatedJoin(t *testing.T) {
	w := newRoleWorld(t)
	w.join("member", "join", sportius.RoleCoach)
	request := w.requests()[0]
	if err := w.decide("owner", request, false); err != nil {
		t.Fatal(err)
	}
	w.join("member", "join", sportius.RoleCoach)
	if len(w.requests()) != 0 {
		t.Fatalf("a repeated join restored the request: %+v", w.requests())
	}
	if err := w.decide("coach", request, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member approval: %v", err)
	}
	if err := w.decide("owner", request, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approval of a rejected request: %v", err)
	}
	requireRoles(t, w.roles("member"))

	w.join("member", "ask again", sportius.RoleCoach)
	if len(w.requests()) != 1 {
		t.Fatal("a new join could not ask again")
	}
}

func TestDecisionAppliesOnlyToTheRolesShown(t *testing.T) {
	w := newRoleWorld(t)
	w.join("member", "join", sportius.RoleCoach)
	shown := w.requests()[0]
	w.join("member", "more", sportius.RoleAdministrator)
	for _, approve := range []bool{true, false} {
		if err := w.decide("owner", shown, approve); !errors.Is(err, ErrConflict) {
			t.Fatalf("decision on a changed request: %v", err)
		}
	}
	reordered := w.requests()[0]
	reordered.RoleIDs = []sportius.RoleID{sportius.RoleAdministrator, sportius.RoleCoach}
	if err := w.decide("owner", reordered, true); err != nil {
		t.Fatal(err)
	}
}

func TestManagerNeedsNoApproval(t *testing.T) {
	w := newRoleWorld(t)
	requireRoles(t, w.join("owner", "join", sportius.RoleOfficial), sportius.RoleCoach, sportius.RoleOfficial)
	if len(w.requests()) != 0 {
		t.Fatalf("requests = %+v", w.requests())
	}
}

func TestInvitationGrantsOnlySuggestedStaffRoles(t *testing.T) {
	w := newRoleWorld(t)
	ctx := context.Background()
	invitation, err := w.service.CreateInvitation(ctx, "owner", sportius.CreateInvitationRequest{
		RequestID: "invite", SpaceID: w.team, Kind: sportius.SpaceKindTeam, InviteeDisplayName: "Morgan",
		SuggestedRoleIDs: roleIDs(sportius.RoleCoach),
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := w.service.AcceptInvitation(ctx, "member", invitation.InvitationID, sportius.AcceptInvitationRequest{
		RequestID: "accept", ClaimToken: w.core.claimToken(invitation.InvitationID),
		RoleIDs: roleIDs(sportius.RolePlayer, sportius.RoleCoach, sportius.RoleAdministrator),
	})
	if err != nil {
		t.Fatal(err)
	}
	requireRoles(t, accepted.RoleIDs, sportius.RolePlayer, sportius.RoleCoach)
	requireRoles(t, w.requests()[0].RoleIDs, sportius.RoleAdministrator)
}

func TestInvalidRoleDecisions(t *testing.T) {
	w := newRoleWorld(t)
	w.join("member", "join", sportius.RoleCoach)
	request := w.requests()[0]
	player, err := w.service.AddTeamPlayer(context.Background(), "owner", w.team, sportius.AddPlayerRequest{RequestID: "p", DisplayName: "No Account"})
	if err != nil {
		t.Fatal(err)
	}
	decision := func(contactID string, roles ...sportius.RoleID) RoleRequest {
		return RoleRequest{ContactID: contactID, RoleIDs: roles}
	}
	for name, tc := range map[string]struct {
		actor   string
		request RoleRequest
		want    error
	}{
		"no actor":        {"", request, ErrInvalid},
		"club role":       {"owner", decision(request.ContactID, sportius.RolePresident), ErrInvalid},
		"no roles":        {"owner", decision(request.ContactID), ErrInvalid},
		"unknown contact": {"owner", decision("absent", sportius.RoleCoach), ErrNotFound},
		"no account":      {"owner", decision(player.Player.ContactID, sportius.RoleCoach), ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			if err := w.decide(tc.actor, tc.request, true); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	if _, err = w.service.ListRoleRequests(context.Background(), "outsider", sportius.SpaceKindTeam, w.team); !errors.Is(err, ErrForbidden) {
		t.Fatalf("outsider listed requests: %v", err)
	}
	if _, err = w.service.ListRoleRequests(context.Background(), "owner", sportius.SpaceKindTeam, "absent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("requests of an unknown team: %v", err)
	}
	w.core.spaceMembers[w.team]["member"] = false
	if err = w.decide("owner", request, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approval for a former member: %v", err)
	}
}

// The requester's contact may be claimed, or the team removed, while a decision
// is being checked.
func TestDecisionIsRefusedWhenItsTargetChanges(t *testing.T) {
	for name, change := range map[string]func(*MemoryRepository){
		"team removed": func(r *MemoryRepository) { delete(r.state.teams, worldApprovalTeam) },
		"contact removed": func(r *MemoryRepository) {
			delete(r.state.teams[worldApprovalTeam].Participants, worldAsker)
		},
		"contact reassigned": func(r *MemoryRepository) {
			participants := r.state.teams[worldApprovalTeam].Participants
			participant := participants[worldAsker]
			participant.UserID = "someone-else"
			participants[worldAsker] = participant
		},
	} {
		t.Run(name, func(t *testing.T) {
			repository := NewMemoryRepository()
			core := seedWorld(t, repository)
			calls := &steps{hook: func(step int, _ string) error {
				if step == 4 { // view, two access checks, then the update
					change(repository)
				}
				return nil
			}}
			core.before = calls.next
			service := NewService(steppedRepository{Repository: repository, steps: calls}, core)
			_, err := service.DecideRoleRequest(context.Background(), "owner", sportius.SpaceKindTeam, worldApprovalTeam, RoleRequestDecision{
				ContactID: worldAsker, RoleIDs: roleIDs(sportius.RoleCoach), Approve: true,
			})
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("error = %v (steps %v)", err, calls.calls)
			}
		})
	}
}

func TestInvitedClubStaffRolesNeedApproval(t *testing.T) {
	fixture := newServiceFixture()
	ctx := context.Background()
	club := createClub(t, fixture, "owner", "create", "Club").Profile.SpaceID
	invitation, err := fixture.service.CreateInvitation(ctx, "owner", sportius.CreateInvitationRequest{
		RequestID: "invite", SpaceID: club, Kind: sportius.SpaceKindClub, InviteeDisplayName: "Morgan",
		SuggestedRoleIDs: roleIDs(sportius.RoleSecretary),
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := fixture.service.AcceptInvitation(ctx, "member", invitation.InvitationID, sportius.AcceptInvitationRequest{
		RequestID: "accept", ClaimToken: fixture.core.claimToken(invitation.InvitationID),
		RoleIDs: roleIDs(sportius.RoleVolunteer, sportius.RoleSecretary, sportius.RolePresident),
	})
	if err != nil {
		t.Fatal(err)
	}
	requireRoles(t, accepted.RoleIDs, sportius.RoleVolunteer, sportius.RoleSecretary)

	requests, err := fixture.service.ListRoleRequests(ctx, "owner", sportius.SpaceKindClub, club)
	if err != nil || len(requests) != 1 || requests[0].UserID != "member" {
		t.Fatalf("requests = %+v, %v", requests, err)
	}
	requireRoles(t, requests[0].RoleIDs, sportius.RolePresident)
	decision := RoleRequestDecision{ContactID: requests[0].ContactID, RoleIDs: requests[0].RoleIDs, Approve: true}
	if _, err = fixture.service.DecideRoleRequest(ctx, "member", sportius.SpaceKindClub, club, decision); !errors.Is(err, ErrForbidden) {
		t.Fatalf("own approval: %v", err)
	}
	participant, err := fixture.service.DecideRoleRequest(ctx, "owner", sportius.SpaceKindClub, club, decision)
	if err != nil {
		t.Fatal(err)
	}
	requireRoles(t, participant.RoleIDs, sportius.RoleVolunteer, sportius.RoleSecretary, sportius.RolePresident)
	stored, err := fixture.service.getClubRecord(ctx, club)
	if err != nil {
		t.Fatal(err)
	}
	requireRoles(t, stored.MemberRoles["member"], participant.RoleIDs...)
	if len(stored.RequestedRoles) != 0 {
		t.Fatalf("requests after approval = %v", stored.RequestedRoles)
	}
}

func TestRoleRequestsOfAnUnknownKindOfSpace(t *testing.T) {
	w := newRoleWorld(t)
	ctx := context.Background()
	if _, err := w.service.ListRoleRequests(ctx, "owner", "league", w.team); !errors.Is(err, ErrInvalid) {
		t.Errorf("list: %v", err)
	}
	if _, err := w.service.DecideRoleRequest(ctx, "owner", "league", w.team, RoleRequestDecision{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("decide: %v", err)
	}
}
