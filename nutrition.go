package main

type Nutrition struct {
	Calories float64 `json:"calories"`
	Protein  float64 `json:"protein"`
	Fat      float64 `json:"fat"`
	Carbs    float64 `json:"carbs"`
}

func (n Nutrition) Portion(grams float64) Nutrition {
	factor := grams / 100
	return Nutrition{n.Calories * factor, n.Protein * factor, n.Fat * factor, n.Carbs * factor}
}

func (n *Nutrition) Add(other Nutrition) {
	n.Calories += other.Calories
	n.Protein += other.Protein
	n.Fat += other.Fat
	n.Carbs += other.Carbs
}
