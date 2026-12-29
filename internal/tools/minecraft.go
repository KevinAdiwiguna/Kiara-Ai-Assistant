package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/llm"
)

type MinecraftAdminFunc func(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error)
type MinecraftActionFunc func(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error)

func (r *Registry) SetMinecraftAdmin(handler MinecraftAdminFunc) {
	r.minecraftAdmin = handler
}

func (r *Registry) SetMinecraftAction(handler MinecraftActionFunc) {
	r.minecraftAction = handler
}

func (r *Registry) minecraftDefinitions() []llm.Tool {
	result := make([]llm.Tool, 0, 2)
	if r.minecraftAction != nil {
		result = append(result, minecraftActDefinition)
	}
	if r.minecraftAdmin != nil {
		result = append(result, minecraftAdminDefinition)
	}
	return result
}

func (r *Registry) minecraftActionTool(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool minecraft_act hanya tersedia untuk Owner")
	}
	if r.minecraftAction == nil {
		return "", errors.New("kontrol bot Minecraft belum dikonfigurasi")
	}
	return r.minecraftAction(ctx, rawArguments, options)
}

func (r *Registry) minecraftAdminTool(ctx context.Context, rawArguments string, options ExecuteOptions) (string, error) {
	if !options.IsOwner {
		return "", errors.New("tool minecraft_ctl hanya tersedia untuk Owner")
	}
	if r.minecraftAdmin == nil {
		return "", errors.New("operator Minecraft belum dikonfigurasi")
	}
	return r.minecraftAdmin(ctx, rawArguments, options)
}

var minecraftActDefinition = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name: "minecraft_act",
		Description: "Kendalikan tubuh pemain Kiara di server Minecraft (khusus Owner). " +
			"Gunakan state di konteks untuk memilih aksi. Actions: follow_player (ikuti pemain), " +
			"move_to (jalan ke koordinat x,y,z), collect_block (ambil block seperti oak_log sejumlah count), " +
			"craft_item (craft item), place_block (taruh block item di koordinat x,y,z), equip_item, eat, " +
			"attack_nearest (serang entity terdekat, opsional entity seperti zombie), look_at (lihat pemain/koordinat), " +
			"chat (kirim pesan ke chat Minecraft), status (lihat state bot), stop (hentikan semua aksi). " +
			"Aksi berjalan beberapa detik; periksa hasil sebelum memutuskan langkah berikutnya.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"action": {"type": "string", "enum": ["follow_player", "move_to", "collect_block", "craft_item", "place_block", "equip_item", "eat", "attack_nearest", "look_at", "chat", "status", "stop"]},
				"player": {"type": "string", "description": "Nama pemain untuk follow_player atau look_at."},
				"x": {"type": "number", "description": "Koordinat X untuk move_to/place_block/look_at."},
				"y": {"type": "number", "description": "Koordinat Y untuk move_to/place_block/look_at."},
				"z": {"type": "number", "description": "Koordinat Z untuk move_to/place_block/look_at."},
				"block": {"type": "string", "description": "Nama block, mis. oak_log, stone, dirt."},
				"item": {"type": "string", "description": "Nama item, mis. oak_planks, wooden_pickaxe, bread."},
				"count": {"type": "integer", "minimum": 1, "maximum": 64, "description": "Jumlah item/block, default 1."},
				"entity": {"type": "string", "description": "Opsional jenis entity untuk attack_nearest, mis. zombie, cow."},
				"message": {"type": "string", "description": "Pesan untuk action chat."}
			},
			"required": ["action"]
		}`),
	},
}

var minecraftAdminDefinition = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name: "minecraft_ctl",
		Description: "Operator server Minecraft lewat RCON (khusus Owner). Actions: status/list_players, " +
			"whitelist_add, whitelist_remove, whitelist_list, kick, ban, pardon, op, deop, tp, give, time_set, " +
			"weather, broadcast, save. Jangan gunakan untuk stop/restart server.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"action": {"type": "string", "enum": ["status", "list_players", "whitelist_add", "whitelist_remove", "whitelist_list", "kick", "ban", "pardon", "op", "deop", "tp", "give", "time_set", "weather", "broadcast", "save"]},
				"player": {"type": "string", "description": "Nama pemain target."},
				"target": {"type": "string", "description": "Target teleport untuk tp (nama pemain lain)."},
				"reason": {"type": "string", "description": "Alasan kick/ban."},
				"item": {"type": "string", "description": "Nama item untuk give, mis. diamond."},
				"count": {"type": "integer", "minimum": 1, "maximum": 6400, "description": "Jumlah item untuk give."},
				"x": {"type": "number", "description": "Koordinat X untuk tp."},
				"y": {"type": "number", "description": "Koordinat Y untuk tp."},
				"z": {"type": "number", "description": "Koordinat Z untuk tp."},
				"value": {"type": "string", "description": "Nilai untuk time_set (day/noon/night/angka) atau weather (clear/rain/thunder)."},
				"message": {"type": "string", "description": "Pesan untuk broadcast."}
			},
			"required": ["action"]
		}`),
	},
}
