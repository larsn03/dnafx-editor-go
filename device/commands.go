package device

// Command and reply opcodes (SPEC §4.2). Reply = request with bit 7 cleared.
// Opcodes marked (cap) are byte-exact from community captures of official
// traffic (SPEC Appendix A); those marked (core) are hardware-verified on a
// DNAfx GiT Core by ekoppen. Model-specific drift (e.g. READ_CURRENT being
// 0xB1 on the original GiT vs 0xB0 on Core) is a Phase-0 item — see risks R1/R4.
const (
	// Requests
	CmdConnect      byte = 0x00 // hello; device answers Info
	CmdSystemGet    byte = 0x8C // (cap) system/extra read; reply layout not yet decoded
	CmdModuleBase   byte = 0x82 // + module index 0..8
	CmdSelectPreset byte = 0x96 // [slot 1..200]; live change, no flash write
	CmdSaveCurrent  byte = 0x97 // [slot, name(14)]; flash write
	CmdFunction     byte = 0x98 // EXP assignment words
	CmdReadAll      byte = 0xA0 // [0]; streams PresetData per preset
	CmdReadPreset   byte = 0xA1 // [slot]
	CmdSaveOther    byte = 0xA3 // [slot, name(14)]; flash write
	CmdInputLevel   byte = 0xA4 // [level 0..21, 0]
	CmdOTGLevel     byte = 0xA7 // [level 0..21, 0]
	CmdReadCurrent  byte = 0xB0 // (core) → ReplyDump; original GiT uses 0xB1
	CmdExpVol       byte = 0xB3 // VOL_SWITCH, VOL_MIN, VOL_MAX
	CmdPage         byte = 0xB4 // [page, 0]; page 5 = preset screen
	CmdWritePreset  byte = 0xC3 // full record → ReplyWriteOK; rename = write with new name
	CmdNames        byte = 0xC1 // IR names → ReplyIRNames

	// Replies
	ReplyInfo        byte = 0x01
	ReplyModuleFirst byte = 0x02 // 0x02..0x0A = module (cmd-2) changed on device
	ReplyPreset      byte = 0x16 // answer to SelectPreset
	ReplyPresetData  byte = 0x20 // stream answer to ReadAll
	ReplyPresetOne   byte = 0x21 // answer to ReadPreset
	ReplyDump        byte = 0x30 // answer to ReadCurrent (0x31 on original GiT)
	ReplyExp         byte = 0x33
	ReplyInputLevel  byte = 0x24
	ReplyOTGLevel    byte = 0x27
	ReplyIRNames     byte = 0x41
	ReplyWriteOK     byte = 0x43
	ReplySystemGet   byte = 0x0C // (unconfirmed; mirrored from CmdSystemGet)
)

// CmdName maps opcodes to human labels for trace output.
func CmdName(b byte) string {
	switch b {
	case CmdConnect:
		return "CONNECT"
	case CmdSystemGet:
		return "SYSTEM_GET"
	case CmdSelectPreset:
		return "SELECT_PRESET"
	case CmdSaveCurrent:
		return "SAVE_CURRENT"
	case CmdFunction:
		return "FUNCTION"
	case CmdReadAll:
		return "READ_ALL"
	case CmdReadPreset:
		return "READ_PRESET"
	case CmdSaveOther:
		return "SAVE_OTHER"
	case CmdInputLevel:
		return "INPUT_LEVEL"
	case CmdOTGLevel:
		return "OTG_LEVEL"
	case CmdReadCurrent:
		return "READ_CURRENT"
	case CmdExpVol:
		return "EXP_VOL"
	case CmdPage:
		return "PAGE"
	case CmdWritePreset:
		return "WRITE_PRESET"
	case CmdNames:
		return "IR_NAMES"
	case ReplyInfo:
		return "INFO"
	case ReplyPreset:
		return "PRESET"
	case ReplyPresetData:
		return "PRESET_DATA"
	case ReplyPresetOne:
		return "PRESET_ONE"
	case ReplyDump:
		return "DUMP"
	case ReplyExp:
		return "EXP"
	case ReplyInputLevel:
		return "INPUT_LEVEL"
	case ReplyOTGLevel:
		return "OTG_LEVEL"
	case ReplyIRNames:
		return "IR_NAMES"
	case ReplyWriteOK:
		return "WRITE_OK"
	}
	if b >= CmdModuleBase && b < CmdModuleBase+9 {
		return "MODULE_PAGE"
	}
	if b >= ReplyModuleFirst && b <= 0x0A {
		return "MODULE_CHANGED"
	}
	return "?"
}
