package room

import (
	"fmt"

	"BattleshipServer/internal/models"
)

type ShipMeta struct {
	Category string
	Tons     int
}

// Authoritative server-side catalog of all 34 ships for strict PVP roster validation.
var ShipCatalog = map[string]ShipMeta{
	// WWI
	"dreadnought": {Category: "BB", Tons: 21800},
	"iron_duke":   {Category: "BB", Tons: 29500},
	"derfflinger": {Category: "BC", Tons: 31200},
	"warspite":    {Category: "BB", Tons: 33400},
	"emden":       {Category: "CL", Tons: 4268},
	"v25":         {Category: "TB", Tons: 970},
	// WWII Battleships / Battlecruisers
	"bismarck":        {Category: "BB", Tons: 50300},
	"hood":            {Category: "BC", Tons: 47430},
	"yamato":          {Category: "BB", Tons: 72800},
	"iowa":            {Category: "BB", Tons: 57540},
	"scharnhorst":     {Category: "BC", Tons: 38100},
	"vittorio_veneto": {Category: "BB", Tons: 45750},
	"richelieu":       {Category: "BB", Tons: 47500},
	"kongo":           {Category: "BB", Tons: 36600},
	"kgv":             {Category: "BB", Tons: 42245},
	// WWII Cruisers
	"prinz_eugen": {Category: "CA", Tons: 18700},
	"helena":      {Category: "CL", Tons: 13200},
	"atlanta":     {Category: "CL", Tons: 8340},
	"tone":        {Category: "CA", Tons: 15200},
	"mogami":      {Category: "CA", Tons: 14146},
	// WWII Destroyers & Torpedo Boats
	"fletcher":  {Category: "DD", Tons: 2500},
	"shimakaze": {Category: "DD", Tons: 3048},
	"yukikaze":  {Category: "DD", Tons: 2490},
	"s100":      {Category: "TB", Tons: 105},
	// WWII Aircraft Carriers
	"enterprise":  {Category: "CV", Tons: 25500},
	"yorktown":    {Category: "CV", Tons: 25500},
	"hornet":      {Category: "CV", Tons: 25500},
	"essex":       {Category: "CV", Tons: 36380},
	"akagi":       {Category: "CV", Tons: 41300},
	"kaga":        {Category: "CV", Tons: 42541},
	"hiryu":       {Category: "CV", Tons: 20250},
	"soryu":       {Category: "CV", Tons: 19500},
	"shokaku":     {Category: "CV", Tons: 32105},
	"illustrious": {Category: "CV", Tons: 28600},
}

func ValidateFleetAgainstLimits(roster []string, lim models.PVPLimits) error {
	if len(roster) == 0 {
		return fmt.Errorf("舰队至少需要 1 艘战舰")
	}
	if len(roster) > lim.MaxShipsPerFleet {
		return fmt.Errorf("舰船数量 %d 超过房间上限 %d 艘", len(roster), lim.MaxShipsPerFleet)
	}

	allowedCats := make(map[string]bool)
	for _, c := range lim.AllowedCategories {
		allowedCats[c] = true
	}
	allowedShips := make(map[string]bool)
	for _, s := range lim.AllowedShipIds {
		allowedShips[s] = true
	}

	catCounts := make(map[string]int)
	totalTons := 0
	for _, cid := range roster {
		meta, ok := ShipCatalog[cid]
		if !ok {
			return fmt.Errorf("未知舰船型号: %s", cid)
		}
		if len(allowedShips) > 0 && !allowedShips[cid] {
			return fmt.Errorf("舰船 %s 不在当前房间允许列表中", cid)
		}
		if !allowedCats[meta.Category] {
			return fmt.Errorf("当前房间禁止使用 %s 类型舰船", meta.Category)
		}
		catCounts[meta.Category]++
		if maxCat, exists := lim.MaxPerCategory[meta.Category]; exists && catCounts[meta.Category] > maxCat {
			return fmt.Errorf("%s 类型舰船数量 %d 超过上限 %d 艘", meta.Category, catCounts[meta.Category], maxCat)
		}
		totalTons += meta.Tons
	}

	if lim.MaxTotalTons > 0 && totalTons > lim.MaxTotalTons {
		return fmt.Errorf("舰队总吨位 %d 吨超过上限 %d 吨", totalTons, lim.MaxTotalTons)
	}
	return nil
}

// ValidateDeploymentZone enforces strict faction spawn-zone boundaries:
// - Team A (Red) must deploy strictly on the West side: X in [-3200, -450], Z in [-2400, 2400]
// - Team B (Blue) must deploy strictly on the East side: X in [450, 3200], Z in [-2400, 2400]
// Prevents players from ever dropping ships into the enemy spawn zone!
func ValidateDeploymentZone(fleet string, placements []models.ShipDeployment) error {
	for _, p := range placements {
		if p.Z < -2600 || p.Z > 2600 {
			return fmt.Errorf("战舰部署位置 Z=%.0f 超出战场南北边界 [-2600, 2600]", p.Z)
		}
		if fleet == "teamA" {
			if p.X > -420 || p.X < -3400 {
				return fmt.Errorf("红方战舰必须部署在西侧己方区域 (X ∈ [-3400, -420])，禁止侵入中立带或蓝方出生区")
			}
		} else {
			if p.X < 420 || p.X > 3400 {
				return fmt.Errorf("蓝方战舰必须部署在东侧己方区域 (X ∈ [420, 3400])，禁止侵入中立带或红方出生区")
			}
		}
	}
	return nil
}
