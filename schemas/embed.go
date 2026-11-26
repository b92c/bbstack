package schemas

import _ "embed"

//go:embed config.schema.json
var ConfigSchema []byte

//go:embed profile.schema.json
var ProfileSchema []byte

//go:embed skill-v2.schema.json
var SkillV2Schema []byte

//go:embed dream-output.schema.json
var DreamOutputSchema []byte
