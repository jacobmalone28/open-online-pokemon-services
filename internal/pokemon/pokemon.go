package pokemon

type Pokemon struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Level    int    `json:"level"`
	Trainer  string `json:"trainer"`
	Nickname string `json:"nickname,omitempty"`
}

type Form struct {
	ID       int    `json:"id"`
	NDexID   int    `json:"ndex_id"`
	Identifier string `json:"identifier"`
	FormName   string `json:"form_name"`
	Type1	string `json:"type1"`
	Type2	string `json:"type2,omitempty"`
	Category string `json:"category"`
	ShapeID int `json:"shape_id"`
	FootprintPath string `json:"footprint_path"`
	ColorID int `json:"color_id"`
	HeightM int `json:"height_m"`
	HeightFt int `json:"height_ft"`
	WeightKG int `json:"weight_kg"`
	WeightLB int `json:"weight_lb"`
	PrimaryAbilityID int `json:"primary_ability_id"`
	SecondaryAbilityID int `json:"secondary_ability_id,omitempty"`
	HiddenAbilityID int `json:"hidden_ability_id,omitempty"`
	EVYieldHP int `json:"ev_yield_hp"`
	EVYieldAttack int `json:"ev_yield_attack"`
	EVYieldDefense int `json:"ev_yield_defense"`
	EVYieldSpecialAttack int `json:"ev_yield_special_attack"`
	EVYieldSpecialDefense int `json:"ev_yield_special_defense"`
	EVYieldSpeed int `json:"ev_yield_speed"`
	BaseStatHP int `json:"base_stat_hp"`
	BaseStatAttack int `json:"base_stat_attack"`
	BaseStatDefense int `json:"base_stat_defense"`
	BaseStatSpecialAttack int `json:"base_stat_special_attack"`
	BaseStatSpecialDefense int `json:"base_stat_special_defense"`
	BaseStatSpeed int `json:"base_stat_speed"`
	BaseExperience int `json:"base_experience"`
	IsDefaultForm bool `json:"is_default_form"`
	TypeWeaknessChartID int `json:"type_weakness_chart_id"`
	IsFirstPartner bool `json:"is_first_partner"`
	IsBaby bool `json:"is_baby"`
	IsMega bool `json:"is_mega"`
	IsGigantamax bool `json:"is_gigantamax"`
	IsLegendary bool `json:"is_legendary"`
	IsMythical bool `json:"is_mythical"`
	IsUltraBeast bool `json:"is_ultra_beast"`
	IsParadox bool `json:"is_paradox"`
	IsFossil bool `json:"is_fossil"`
	OriginRegionID int `json:"origin_region_id"`
	
}	