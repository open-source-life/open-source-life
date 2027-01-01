package app

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

var compiledSchemas sync.Map

func compiledSchema(ref string) (*jsonschema.Schema, error) {
	if cached, ok := compiledSchemas.Load(ref); ok {
		return cached.(*jsonschema.Schema), nil
	}
	raw, err := contracts.Schema(ref)
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	var schema any
	if err = json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	if err = compiler.AddResource("urn:osl:"+ref, schema); err != nil {
		return nil, err
	}
	compiled, err := compiler.Compile("urn:osl:" + ref)
	if err != nil {
		return nil, err
	}
	compiledSchemas.Store(ref, compiled)
	return compiled, nil
}

// Authored content is stored in SQLite. The body is literal Markdown; metadata
// lives in typed fields.
func mergeDocument(item *model.Item, p model.Object) error {
	if item.Fields == nil {
		item.Fields = model.Object{}
	}
	if body, ok := p["body"].(string); ok {
		item.Body = body
	}
	if v, ok := p["fields"]; ok {
		fields, ok := v.(map[string]any)
		if !ok {
			return fault("invalid_fields", "fields must be an object")
		}
		for key, value := range fields {
			item.Fields[key] = value
		}
		if item.StreamID == "time_entries" {
			for _, timeKey := range []string{"start_time", "end_time"} {
				if rawTime, ok := item.Fields[timeKey].(string); ok && rawTime != "" {
					if parsed, err := time.Parse(time.RFC3339Nano, rawTime); err == nil {
						item.Fields[timeKey] = parsed.UTC().Format(time.RFC3339Nano)
					}
				} else if rawTime == "" && timeKey == "end_time" {
					if _, exists := item.Fields[timeKey]; exists && item.Fields[timeKey] == "" {
						item.Fields[timeKey] = nil
					}
				}
			}
		}
		if item.StreamID == "mood" {
			if rawTime, ok := item.Fields["recorded_at"].(string); ok && strings.TrimSpace(rawTime) != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawTime)); err == nil {
					item.Fields["recorded_at"] = parsed.UTC().Format(time.RFC3339Nano)
				}
			} else if stringValue(item.Fields, "recorded_at") == "" {
				item.Fields["recorded_at"] = Now()
			}
			emKey := strings.ToLower(strings.TrimSpace(stringValue(item.Fields, "emotion")))
			if emKey != "" {
				item.Fields["emotion"] = emKey
			}
			if spec, ok := willcoxFeelings[emKey]; ok {
				if stringValue(item.Fields, "core") == "" {
					item.Fields["core"] = spec.core
				}
				if stringValue(item.Fields, "secondary") == "" && spec.secondary != "" {
					item.Fields["secondary"] = spec.secondary
				}
				if intValue(item.Fields, "ring") == 0 {
					item.Fields["ring"] = spec.ring
				}
				if _, okVal := item.Fields["valence"]; !okVal {
					item.Fields["valence"] = spec.valence
				}
				if _, okAr := item.Fields["arousal"]; !okAr {
					item.Fields["arousal"] = spec.arousal
				}
				if _, okV := item.Fields["value"]; !okV {
					item.Fields["value"] = item.Fields["valence"]
				}
				if strings.TrimSpace(stringValue(item.Fields, "title")) == "" {
					item.Fields["title"] = spec.label
				}
			} else if strings.TrimSpace(stringValue(item.Fields, "title")) == "" && emKey != "" {
				item.Fields["title"] = strings.ToUpper(emKey[:1]) + emKey[1:]
			}
		}
	}
	return nil
}

type willcoxSpec struct {
	label     string
	core      string
	secondary string
	ring      int
	valence   float64
	arousal   float64
}

// Gloria Willcox's Feeling Wheel (1982): 6 core, 36 secondary, and 36 outer feelings.
var willcoxFeelings = map[string]willcoxSpec{
	// Joyful
	"joyful":      {label: "Joyful", core: "joyful", ring: 1, valence: 0.85, arousal: 0.45},
	"excited":     {label: "Excited", core: "joyful", ring: 2, valence: 0.85, arousal: 0.80},
	"daring":      {label: "Daring", core: "joyful", secondary: "excited", ring: 3, valence: 0.70, arousal: 0.85},
	"sensuous":    {label: "Sensuous", core: "joyful", ring: 2, valence: 0.75, arousal: 0.40},
	"fascinating": {label: "Fascinating", core: "joyful", secondary: "sensuous", ring: 3, valence: 0.75, arousal: 0.55},
	"energetic":   {label: "Energetic", core: "joyful", ring: 2, valence: 0.80, arousal: 0.85},
	"stimulating": {label: "Stimulating", core: "joyful", secondary: "energetic", ring: 3, valence: 0.75, arousal: 0.75},
	"cheerful":    {label: "Cheerful", core: "joyful", ring: 2, valence: 0.85, arousal: 0.50},
	"amused":      {label: "Amused", core: "joyful", secondary: "cheerful", ring: 3, valence: 0.80, arousal: 0.45},
	"creative":    {label: "Creative", core: "joyful", ring: 2, valence: 0.75, arousal: 0.50},
	"extravagant": {label: "Extravagant", core: "joyful", secondary: "creative", ring: 3, valence: 0.65, arousal: 0.70},
	"aware":       {label: "Aware", core: "joyful", ring: 2, valence: 0.60, arousal: 0.25},
	"delightful":  {label: "Delightful", core: "joyful", secondary: "aware", ring: 3, valence: 0.90, arousal: 0.45},
	// Powerful
	"powerful":    {label: "Powerful", core: "powerful", ring: 1, valence: 0.75, arousal: 0.55},
	"faithful":    {label: "Faithful", core: "powerful", ring: 2, valence: 0.65, arousal: 0.15},
	"confident":   {label: "Confident", core: "powerful", secondary: "faithful", ring: 3, valence: 0.80, arousal: 0.45},
	"important":   {label: "Important", core: "powerful", ring: 2, valence: 0.65, arousal: 0.35},
	"discerning":  {label: "Discerning", core: "powerful", secondary: "important", ring: 3, valence: 0.55, arousal: 0.25},
	"hopeful":     {label: "Hopeful", core: "powerful", ring: 2, valence: 0.75, arousal: 0.35},
	"surprised":   {label: "Surprised", core: "powerful", secondary: "hopeful", ring: 3, valence: 0.30, arousal: 0.80},
	"appreciated": {label: "Appreciated", core: "powerful", ring: 2, valence: 0.80, arousal: 0.20},
	"valuable":    {label: "Valuable", core: "powerful", secondary: "appreciated", ring: 3, valence: 0.80, arousal: 0.25},
	"respected":   {label: "Respected", core: "powerful", ring: 2, valence: 0.80, arousal: 0.25},
	"worthwhile":  {label: "Worthwhile", core: "powerful", secondary: "respected", ring: 3, valence: 0.75, arousal: 0.20},
	"proud":       {label: "Proud", core: "powerful", ring: 2, valence: 0.85, arousal: 0.50},
	"successful":  {label: "Successful", core: "powerful", secondary: "proud", ring: 3, valence: 0.90, arousal: 0.55},
	// Peaceful
	"peaceful":    {label: "Peaceful", core: "peaceful", ring: 1, valence: 0.75, arousal: -0.50},
	"content":     {label: "Content", core: "peaceful", ring: 2, valence: 0.75, arousal: -0.45},
	"relaxed":     {label: "Relaxed", core: "peaceful", secondary: "content", ring: 3, valence: 0.75, arousal: -0.60},
	"thoughtful":  {label: "Thoughtful", core: "peaceful", ring: 2, valence: 0.45, arousal: -0.25},
	"pensive":     {label: "Pensive", core: "peaceful", secondary: "thoughtful", ring: 3, valence: 0.20, arousal: -0.35},
	"intimate":    {label: "Intimate", core: "peaceful", ring: 2, valence: 0.80, arousal: -0.20},
	"responsive":  {label: "Responsive", core: "peaceful", secondary: "intimate", ring: 3, valence: 0.65, arousal: 0.05},
	"loving":      {label: "Loving", core: "peaceful", ring: 2, valence: 0.90, arousal: -0.10},
	"serene":      {label: "Serene", core: "peaceful", secondary: "loving", ring: 3, valence: 0.80, arousal: -0.65},
	"trusting":    {label: "Trusting", core: "peaceful", ring: 2, valence: 0.70, arousal: -0.25},
	"sentimental": {label: "Sentimental", core: "peaceful", secondary: "trusting", ring: 3, valence: 0.40, arousal: -0.35},
	"nurturing":   {label: "Nurturing", core: "peaceful", ring: 2, valence: 0.80, arousal: -0.15},
	"thankful":    {label: "Thankful", core: "peaceful", secondary: "nurturing", ring: 3, valence: 0.85, arousal: -0.20},
	// Sad
	"sad":        {label: "Sad", core: "sad", ring: 1, valence: -0.75, arousal: -0.50},
	"sleepy":     {label: "Sleepy", core: "sad", ring: 2, valence: -0.25, arousal: -0.80},
	"apathetic":  {label: "Apathetic", core: "sad", secondary: "sleepy", ring: 3, valence: -0.50, arousal: -0.75},
	"bored":      {label: "Bored", core: "sad", ring: 2, valence: -0.40, arousal: -0.65},
	"tired":      {label: "Tired", core: "sad", secondary: "bored", ring: 3, valence: -0.35, arousal: -0.75},
	"lonely":     {label: "Lonely", core: "sad", ring: 2, valence: -0.75, arousal: -0.55},
	"isolated":   {label: "Isolated", core: "sad", secondary: "lonely", ring: 3, valence: -0.80, arousal: -0.60},
	"depressed":  {label: "Depressed", core: "sad", ring: 2, valence: -0.90, arousal: -0.70},
	"inferior":   {label: "Inferior", core: "sad", secondary: "depressed", ring: 3, valence: -0.80, arousal: -0.45},
	"ashamed":    {label: "Ashamed", core: "sad", ring: 2, valence: -0.80, arousal: -0.25},
	"stupid":     {label: "Stupid", core: "sad", secondary: "ashamed", ring: 3, valence: -0.75, arousal: -0.30},
	"guilty":     {label: "Guilty", core: "sad", ring: 2, valence: -0.75, arousal: -0.20},
	"remorseful": {label: "Remorseful", core: "sad", secondary: "guilty", ring: 3, valence: -0.75, arousal: -0.35},
	// Mad
	"mad":        {label: "Mad", core: "mad", ring: 1, valence: -0.80, arousal: 0.75},
	"hurt":       {label: "Hurt", core: "mad", ring: 2, valence: -0.75, arousal: 0.25},
	"jealous":    {label: "Jealous", core: "mad", secondary: "hurt", ring: 3, valence: -0.70, arousal: 0.50},
	"hostile":    {label: "Hostile", core: "mad", ring: 2, valence: -0.85, arousal: 0.80},
	"sarcastic":  {label: "Sarcastic", core: "mad", secondary: "hostile", ring: 3, valence: -0.45, arousal: 0.30},
	"angry":      {label: "Angry", core: "mad", ring: 2, valence: -0.80, arousal: 0.80},
	"frustrated": {label: "Frustrated", core: "mad", secondary: "angry", ring: 3, valence: -0.70, arousal: 0.65},
	"selfish":    {label: "Selfish", core: "mad", ring: 2, valence: -0.55, arousal: 0.25},
	"distant":    {label: "Distant", core: "mad", secondary: "selfish", ring: 3, valence: -0.45, arousal: -0.35},
	"hateful":    {label: "Hateful", core: "mad", ring: 2, valence: -0.95, arousal: 0.80},
	"irritated":  {label: "Irritated", core: "mad", secondary: "hateful", ring: 3, valence: -0.60, arousal: 0.55},
	"critical":   {label: "Critical", core: "mad", ring: 2, valence: -0.55, arousal: 0.40},
	"skeptical":  {label: "Skeptical", core: "mad", secondary: "critical", ring: 3, valence: -0.30, arousal: 0.20},
	// Scared
	"scared":        {label: "Scared", core: "scared", ring: 1, valence: -0.75, arousal: 0.70},
	"rejected":      {label: "Rejected", core: "scared", ring: 2, valence: -0.80, arousal: 0.20},
	"bewildered":    {label: "Bewildered", core: "scared", secondary: "rejected", ring: 3, valence: -0.50, arousal: 0.45},
	"confused":      {label: "Confused", core: "scared", ring: 2, valence: -0.45, arousal: 0.35},
	"discouraged":   {label: "Discouraged", core: "scared", secondary: "confused", ring: 3, valence: -0.65, arousal: -0.30},
	"helpless":      {label: "Helpless", core: "scared", ring: 2, valence: -0.80, arousal: 0.15},
	"insignificant": {label: "Insignificant", core: "scared", secondary: "helpless", ring: 3, valence: -0.75, arousal: -0.35},
	"submissive":    {label: "Submissive", core: "scared", ring: 2, valence: -0.45, arousal: -0.25},
	"inadequate":    {label: "Inadequate", core: "scared", secondary: "submissive", ring: 3, valence: -0.75, arousal: -0.15},
	"insecure":      {label: "Insecure", core: "scared", ring: 2, valence: -0.65, arousal: 0.40},
	"embarrassed":   {label: "Embarrassed", core: "scared", secondary: "insecure", ring: 3, valence: -0.65, arousal: 0.50},
	"anxious":       {label: "Anxious", core: "scared", ring: 2, valence: -0.70, arousal: 0.75},
	"overwhelmed":   {label: "Overwhelmed", core: "scared", secondary: "anxious", ring: 3, valence: -0.75, arousal: 0.85},
}

// Equal JSON values remain read-only-safe after a transport changes numeric Go
// types or spelling (for example 1, 1.0 and json.Number("1e0")).
func equalJSON(a, b any) bool {
	decode := func(value any) any {
		var decoded any
		d := json.NewDecoder(strings.NewReader(JSON(value)))
		d.UseNumber()
		_ = d.Decode(&decoded)
		return decoded
	}
	var equal func(any, any) bool
	equal = func(a, b any) bool {
		switch x := a.(type) {
		case json.Number:
			y, ok := b.(json.Number)
			if !ok {
				return false
			}
			xn, xok := new(big.Rat).SetString(string(x))
			yn, yok := new(big.Rat).SetString(string(y))
			return xok && yok && xn.Cmp(yn) == 0
		case map[string]any:
			y, ok := b.(map[string]any)
			if !ok || len(x) != len(y) {
				return false
			}
			for key, value := range x {
				other, exists := y[key]
				if !exists || !equal(value, other) {
					return false
				}
			}
			return true
		case []any:
			y, ok := b.([]any)
			if !ok || len(x) != len(y) {
				return false
			}
			for i, value := range x {
				if !equal(value, y[i]) {
					return false
				}
			}
			return true
		default:
			return a == b
		}
	}
	return equal(decode(a), decode(b))
}

func validateItem(d model.Definition, old, item model.Item, exists bool) error {
	declared := map[string]model.Field{}
	for _, field := range d.Fields {
		declared[field.Path] = field
	}
	for name, value := range item.Fields {
		previous, known := old.Fields[name]
		if known && equalJSON(previous, value) {
			continue
		}
		field, ok := declared[name]
		if !ok || !field.Editable {
			return fault("protected_field", "Only declared editable fields may change: "+name)
		}
	}
	for _, k := range []string{"protected", "source_owned"} {
		if !equalJSON(item.Fields[k], old.Fields[k]) {
			return fault("protected_field", "Source metadata cannot be edited")
		}
	}
	for _, f := range d.Fields {
		value, ok := item.Fields[f.Path]
		if f.Required && (!ok || value == nil || value == "") {
			return fault("required_field", f.Label+" is required")
		}
		if !ok {
			continue
		}
		if !f.Editable && (!exists || !equalJSON(value, old.Fields[f.Path])) {
			return fault("protected_field", f.Label+" is source-owned")
		}
		if len(f.Enum) > 0 && !slices.Contains(f.Enum, fmt.Sprint(value)) {
			return fault("invalid_field", f.Label+" has an unsupported value")
		}
	}
	compiled, err := compiledSchema(d.SchemaRef)
	if err != nil {
		return err
	}
	var fields any
	json.Unmarshal([]byte(JSON(item.Fields)), &fields)
	if err = compiled.Validate(fields); err != nil {
		return fault("invalid_fields", err.Error())
	}
	if d.ID == "time_entries" {
		startRaw := stringValue(item.Fields, "start_time")
		startAt, parseErr := time.Parse(time.RFC3339Nano, startRaw)
		if parseErr != nil {
			return fault("invalid_time", "start_time must be RFC3339 with timezone")
		}
		if endVal, ok := item.Fields["end_time"]; ok && endVal != nil {
			endRaw, okStr := endVal.(string)
			if !okStr {
				return fault("invalid_time", "end_time must be RFC3339 with timezone or null")
			}
			endAt, endErr := time.Parse(time.RFC3339Nano, endRaw)
			if endErr != nil {
				return fault("invalid_time", "end_time must be RFC3339 with timezone")
			}
			if endAt.Before(startAt) {
				return fault("invalid_range", "End time cannot precede start time")
			}
		}
	}
	if d.ID == "mood" {
		if raw := stringValue(item.Fields, "recorded_at"); raw != "" {
			if _, parseErr := time.Parse(time.RFC3339Nano, raw); parseErr != nil {
				return fault("invalid_time", "recorded_at must be RFC3339 with timezone")
			}
		}
	}
	for _, b := range d.Behaviors {
		switch b.Kind {
		case "document":
		case "status":
			v := fmt.Sprint(item.Fields[b.Field])
			previous := fmt.Sprint(old.Fields[b.Field])
			if !slices.Contains(b.Values, v) {
				return fault("invalid_status", "Unsupported status")
			}
			if !exists && len(b.Values) > 0 && v != b.Values[0] {
				return fault("invalid_transition", "New items start at "+b.Values[0])
			}
			if exists && v != previous && !slices.Contains(b.Transitions[previous], v) {
				return fault("invalid_transition", "Status transition is not allowed")
			}
		default:
			return fault("unsupported_behavior", "This runtime cannot edit this behavior")
		}
	}
	return nil
}
