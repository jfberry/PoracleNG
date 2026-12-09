package slash

import (
	"regexp"

	"github.com/disgoorg/disgo/discord"

	"github.com/pokemon/poracleng/processor/internal/i18n"
)

// poracleToDiscord maps Poracle locale codes (as used in the i18n bundle and
// the humans.language column) to the discord.Locale constants Discord
// expects in name_localizations / description_localizations.
//
// Not every Poracle locale has a corresponding Discord locale (Discord does
// not ship nb-NO, for instance). Unmapped locales are skipped silently —
// localizationsForKey simply won't emit an entry for them.
var poracleToDiscord = map[string]discord.Locale{
	"de":    discord.LocaleGerman,
	"fr":    discord.LocaleFrench,
	"es":    discord.LocaleSpanishES,
	"it":    discord.LocaleItalian,
	"nl":    discord.LocaleDutch,
	"pl":    discord.LocalePolish,
	"ru":    discord.LocaleRussian,
	"ja":    discord.LocaleJapanese,
	"zh-cn": discord.LocaleChineseCN,
	"zh-tw": discord.LocaleChineseTW,
	"ko":    discord.LocaleKorean,
	"sv":    discord.LocaleSwedish,
	"pt-br": discord.LocalePortugueseBR,
}

// slashNameRe matches Discord's slash command name regex: 1..32 chars of
// letters (any script), digits, underscore, or hyphen. Discord also requires
// names to be lowercase, but our i18n key values are author-supplied — we
// only enforce the character-set/length constraint here so a stray "Verfolge"
// in a translator's bundle doesn't reject the whole sync.
var slashNameRe = regexp.MustCompile(`^[\p{L}\p{N}_-]{1,32}$`)

// validSlashName reports whether s is a syntactically valid Discord slash
// command name. Used by both the primary name resolver (definitions.go) and
// the localization map builder (localizationsForKey) to drop invalid entries
// rather than poison the entire sync.
func validSlashName(s string) bool {
	return slashNameRe.MatchString(s)
}

// lookupEnglishOrFallback reads `key` from the bundle's English translator and
// returns the value if present and non-empty; otherwise returns `fallback`.
// Skips the slash-name regex — use this for descriptions and choice labels,
// which permit spaces and punctuation.
//
// Used by the option/choice localization helpers below to source the canonical
// English text. The hardcoded English in the option builders is the safety net
// for when the bundle hasn't been seeded with the slash.opt.* / slash.choice.*
// key yet — degrading to readable English beats emitting raw key text.
func lookupEnglishOrFallback(bundle *i18n.Bundle, key, fallback string) string {
	if bundle == nil {
		return fallback
	}
	en := bundle.For("en")
	if en == nil {
		return fallback
	}
	// Translator.T returns the key itself when missing; treat that as absent.
	val := en.T(key)
	if val == "" || val == key {
		return fallback
	}
	return val
}

// optName returns the English option name + its Discord locale map. Reads
// slash.opt.<key>. If the English value is missing or fails Discord's slash-
// name regex, falls back to canonFallback (the hardcoded English in the option
// builder) and returns a nil localizations map.
//
// A nil map omits the field from the wire payload (the disgo fields are
// omitempty).
func optName(bundle *i18n.Bundle, key, canonFallback string) (string, map[discord.Locale]string) {
	full := "slash.opt." + key
	name := lookupEnglishOrFallback(bundle, full, canonFallback)
	if !validSlashName(name) {
		// English translation isn't a valid slash name (e.g. contains
		// spaces). Drop back to the canonical English and emit no
		// localizations either — translators that mirrored the
		// invalid form would just be filtered by validateName anyway.
		return canonFallback, nil
	}
	return name, localizationsForKey(bundle, full, true /* validateName */)
}

// optDesc returns the English option description + its Discord locale map.
// Reads slash.opt.<key>.desc. Falls back to canonFallback when the English
// value is missing. Descriptions are not regex-validated.
func optDesc(bundle *i18n.Bundle, key, canonFallback string) (string, map[discord.Locale]string) {
	full := "slash.opt." + key + ".desc"
	desc := lookupEnglishOrFallback(bundle, full, canonFallback)
	return desc, localizationsForKey(bundle, full, false /* validateName */)
}

// choiceName returns the English choice display label + its Discord locale
// map. Reads slash.choice.<key>. Falls back to canonFallback when the English
// value is missing. Choice labels are not regex-validated — only the Value
// field matters for routing, and that stays canonical English.
func choiceName(bundle *i18n.Bundle, key, canonFallback string) (string, map[discord.Locale]string) {
	full := "slash.choice." + key
	name := lookupEnglishOrFallback(bundle, full, canonFallback)
	return name, localizationsForKey(bundle, full, false /* validateName */)
}

// localizationsForKey walks every loaded language in the bundle, looks up
// the given i18n key in each, and returns a Discord-locale-keyed map of the
// non-English values that have a real entry in that language.
//
// Behaviour:
//   - English is always skipped: its value is the primary Name/Description,
//     not a localization.
//   - Languages with no Discord-locale mapping are skipped silently.
//   - The lookup deliberately bypasses the English-fallback chain: we read
//     the translator's own message map directly so a German translator
//     missing a slash.cmd.* key does NOT emit "track" via the fallback.
//     Discord ignores localizations that match the primary anyway, but the
//     extra weight just bloats the payload (and the fingerprint) for no
//     user-visible gain.
//   - Empty values are skipped.
//   - When validateName=true, values that don't match Discord's slash-name
//     regex are dropped. Used for name_localizations only; descriptions can
//     contain spaces/punctuation so we skip the check there.
//
// Returns nil when no localization survives the filters, which omits
// name_localizations / description_localizations from the payload.
func localizationsForKey(bundle *i18n.Bundle, key string, validateName bool) map[discord.Locale]string {
	if bundle == nil {
		return nil
	}
	out := map[discord.Locale]string{}
	for _, lang := range bundle.LoadedLanguages() {
		if lang == "en" {
			continue
		}
		discordCode, ok := poracleToDiscord[lang]
		if !ok {
			continue
		}
		tr := bundle.For(lang)
		if tr == nil {
			continue
		}
		// Read the translator's own messages directly to avoid the
		// English fallback path Translator.T uses for missing keys.
		val, ok := tr.Messages()[key]
		if !ok || val == "" {
			continue
		}
		if validateName && !validSlashName(val) {
			continue
		}
		out[discordCode] = val
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
