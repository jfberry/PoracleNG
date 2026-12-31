package tracker

import (
	"testing"
	"time"
)

func TestActivePokemonTracker_RegisterAndGet(t *testing.T) {
	apt := NewActivePokemonTracker(50)

	future := time.Now().Unix() + 3600

	apt.Register("cell1", "user1", "enc1", ActivePokemon{
		PokemonID:     1,
		Form:          0,
		IV:            98.0,
		CP:            2500,
		Latitude:      40.0,
		Longitude:     -74.0,
		DisappearTime: future,
		Boosted:       true,         // boosted by clear
		Types:         []int{4, 12}, // poison, grass — grass boosted by clear (1)
	})

	apt.Register("cell1", "user1", "enc2", ActivePokemon{
		PokemonID:     7,
		Form:          0,
		IV:            89.0,
		CP:            1800,
		Latitude:      40.1,
		Longitude:     -74.1,
		DisappearTime: future,
		Boosted:       false,    // not boosted
		Types:         []int{7}, // water — boosted by rainy (2)
	})

	// Weather changes from clear (1) to rainy (2)
	// - Bulbasaur (grass): was boosted by clear, rainy doesn't boost grass → affected (losing boost)
	// - Squirtle (water): was not boosted, rainy boosts water → affected (gaining boost)
	affected := apt.GetAffectedPokemon("cell1", "user1", 2, 10)
	if len(affected) != 2 {
		t.Fatalf("expected 2 affected, got %d", len(affected))
	}

	// Weather changes from clear (1) to cloudy (4)
	// - Bulbasaur (poison/grass): was boosted by clear (grass), cloudy boosts poison → still boosted, NOT affected
	// - Squirtle (water): was not boosted, cloudy doesn't boost water → NOT affected
	affected = apt.GetAffectedPokemon("cell1", "user1", 4, 10)
	if len(affected) != 0 {
		t.Fatalf("expected 0 affected for cloudy, got %d", len(affected))
	}
}

func TestActivePokemonTracker_ExpiryEviction(t *testing.T) {
	apt := NewActivePokemonTracker(50)

	past := time.Now().Unix() - 10
	future := time.Now().Unix() + 3600

	apt.Register("cell1", "user1", "enc_expired", ActivePokemon{
		PokemonID:     1,
		DisappearTime: past,
		Boosted:       true,
		Types:         []int{12},
	})
	apt.Register("cell1", "user1", "enc_active", ActivePokemon{
		PokemonID:     7,
		DisappearTime: future,
		Boosted:       false,
		Types:         []int{7},
	})

	// The expired entry should be pruned; only the active water pokemon should show
	affected := apt.GetAffectedPokemon("cell1", "user1", 2, 10)
	if len(affected) != 1 {
		t.Fatalf("expected 1 affected after expiry, got %d", len(affected))
	}
	if affected[0].PokemonID != 7 {
		t.Errorf("expected pokemon 7, got %d", affected[0].PokemonID)
	}
}

func TestActivePokemonTracker_MaxPerUser(t *testing.T) {
	apt := NewActivePokemonTracker(3)

	future := time.Now().Unix() + 3600

	for i := range 5 {
		apt.Register("cell1", "user1", encID(i), ActivePokemon{
			PokemonID:     i + 1,
			DisappearTime: future + int64(i),
			Boosted:       false,
			Types:         []int{7},
		})
	}

	// Should have at most 3 entries
	apt.mu.Lock()
	count := len(apt.cells["cell1"]["user1"])
	apt.mu.Unlock()

	if count > 3 {
		t.Errorf("expected at most 3 entries, got %d", count)
	}
}

func TestActivePokemonTracker_MaxCount(t *testing.T) {
	apt := NewActivePokemonTracker(50)

	future := time.Now().Unix() + 3600

	for i := range 10 {
		apt.Register("cell1", "user1", encID(i), ActivePokemon{
			PokemonID:     i + 1,
			DisappearTime: future,
			Boosted:       false,
			Types:         []int{7}, // water, boosted by rainy
		})
	}

	affected := apt.GetAffectedPokemon("cell1", "user1", 2, 3)
	if len(affected) != 3 {
		t.Errorf("expected maxCount=3, got %d", len(affected))
	}
}

func TestActivePokemonTracker_EmptyCellUser(t *testing.T) {
	apt := NewActivePokemonTracker(50)

	affected := apt.GetAffectedPokemon("nonexistent", "nobody", 2, 10)
	if affected != nil {
		t.Errorf("expected nil for nonexistent cell/user, got %v", affected)
	}
}

func encID(i int) string {
	return "enc" + string(rune('A'+i))
}

// TestActivePokemonTracker_ResentUnderNewWeather covers Golbat re-sending a
// pokemon under the new weather before the weather change is processed. The
// re-send overwrites the stored boost flag with the post-change state, so a
// check against that flag sees no flip and silently drops the weather alert.
// Affected-ness must come from the first sighting's boost, not the latest.
func TestActivePokemonTracker_ResentUnderNewWeather(t *testing.T) {
	apt := NewActivePokemonTracker(50)
	future := time.Now().Unix() + 3600

	// Squirtle (water) first seen under clear (1): not boosted.
	apt.Register("cell1", "user1", "enc1", ActivePokemon{
		PokemonID: 7, DisappearTime: future, Boosted: false, Types: []int{11},
	})
	// Re-sent under rain (2) before the 1→2 change event is handled.
	apt.Register("cell1", "user1", "enc1", ActivePokemon{
		PokemonID: 7, DisappearTime: future, Boosted: true, Types: []int{11},
	})

	affected := apt.GetAffectedPokemon("cell1", "user1", 2, 10)
	if len(affected) != 1 {
		t.Fatalf("expected the re-sent squirtle to count as affected by clear→rain, got %d", len(affected))
	}
}

// TestActivePokemonTracker_FirstSeenUnderNewWeather covers a pokemon first
// seen after the weather changed, but before the change event is handled
// (the weather webhook lands a few seconds after the hour's first spawns).
// The user's alert already showed the boosted stats, so the change alters
// nothing they were told and the pokemon must not be listed.
func TestActivePokemonTracker_FirstSeenUnderNewWeather(t *testing.T) {
	apt := NewActivePokemonTracker(50)
	future := time.Now().Unix() + 3600

	// Eevee (normal, 1) first seen already boosted by partly cloudy (3).
	apt.Register("cell1", "user1", "enc1", ActivePokemon{
		PokemonID: 133, DisappearTime: future, Boosted: true, Types: []int{1},
	})

	// Windy (6) → partly cloudy (3) is processed afterwards.
	if affected := apt.GetAffectedPokemon("cell1", "user1", 3, 10); len(affected) != 0 {
		t.Fatalf("expected an eevee first seen boosted under partly cloudy to be unaffected by windy→partly cloudy, got %d", len(affected))
	}
}
