package com.k4wai1.wuwatappo

import org.json.JSONArray
import org.json.JSONObject

data class AppearanceRow(
    val id: Long,
    val name: String,
    val rarity: String,
    val quantity: Long,
    val owned: Boolean,
    val locked: Boolean,
    val favorite: Boolean,
    val universal: Boolean,
    val selected: Boolean
)

fun parseAppearanceList(raw: String): List<AppearanceRow> {
    val root = JSONObject(raw)
    val arr = root.optJSONArray("items") ?: return emptyList()
    val out = ArrayList<AppearanceRow>(arr.length())
    for (i in 0 until arr.length()) {
        val o = arr.optJSONObject(i) ?: continue
        val qty = o.optLong("quantity", 0L)
        val owned = if (o.has("owned")) o.optBoolean("owned", qty > 0L) else qty > 0L
        val locked = if (o.has("locked")) o.optBoolean("locked", !owned) else !owned
        out.add(
            AppearanceRow(
                id = o.optLong("asset_id", 0L),
                name = o.optString("asset_name", ""),
                rarity = o.optString("rarity", ""),
                quantity = qty,
                owned = owned,
                locked = locked,
                favorite = o.optLong("is_collect", 0L) != 0L,
                universal = o.optBoolean("universal", false),
                selected = o.optBoolean("selected", false)
            )
        )
    }
    return out
}

data class ChestRow(
    val place: String,
    val nextTimeMs: Long,
    val remainingMs: Long,
    val ready: Boolean,
    val visualCooldownMs: Long,
    val missingClicks: Long
)

data class ChestsView(
    val chests: List<ChestRow>,
    val serverTimeMs: Long,
    val visualCooldownMs: Long,
    val templateCooldownMs: Long
)

fun parseChests(raw: String): ChestsView {
    val root = JSONObject(raw)
    val arr = root.optJSONArray("chests")
    val list = ArrayList<ChestRow>()
    if (arr != null) {
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            list.add(
                ChestRow(
                    place = o.optString("place", ""),
                    nextTimeMs = o.optLong("next_time_ms", 0L),
                    remainingMs = o.optLong("remaining_ms", 0L),
                    ready = o.optBoolean("ready", false),
                    visualCooldownMs = o.optLong("visual_cooldown_ms", 0L),
                    missingClicks = o.optLong("missing_clicks", 0L)
                )
            )
        }
    }
    return ChestsView(
        chests = list,
        serverTimeMs = root.optLong("server_time_ms", 0L),
        visualCooldownMs = root.optLong("visual_cooldown_ms", 0L),
        templateCooldownMs = root.optLong("template_cooldown_ms", 0L)
    )
}

data class RewardRow(
    val clickConsume: Long,
    val assetName: String,
    val assetType: String,
    val assetId: Long,
    val rarityType: String,
    val isDuplicate: Boolean
)

fun parseReward(raw: String): RewardRow {
    val o = JSONObject(raw)
    return RewardRow(
        clickConsume = o.optLong("click_consume", 0L),
        assetName = o.optString("asset_name", ""),
        assetType = o.optString("asset_type", ""),
        assetId = o.optLong("asset_id", 0L),
        rarityType = o.optString("rarity_type", ""),
        isDuplicate = o.optBoolean("is_duplicate", false) || o.optBoolean("duplicate", false)
    )
}

fun parseEmoteIDs(raw: String): List<Long> {
    val arr = try {
        JSONArray(raw)
    } catch (_: Throwable) {
        return emptyList()
    }
    val out = ArrayList<Long>(arr.length())
    for (i in 0 until arr.length()) {
        val id = arr.optLong(i, 0L)
        if (id > 0L) out.add(id)
    }
    return out
}

fun formatRemaining(ms: Long): String {
    if (ms <= 0L) return "0:00"
    val totalSec = (ms + 999L) / 1000L
    val h = totalSec / 3600L
    val m = (totalSec % 3600L) / 60L
    val s = totalSec % 60L
    return if (h > 0L) {
        String.format(java.util.Locale.US, "%dh %02dm %02ds", h, m, s)
    } else {
        String.format(java.util.Locale.US, "%02d:%02d", m, s)
    }
}

fun formatScale(sf: Double): String = String.format(java.util.Locale.US, "%.2f×", sf)
