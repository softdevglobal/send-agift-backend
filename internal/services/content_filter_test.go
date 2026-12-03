package services

import "testing"

func TestContainsObjectionable(t *testing.T) {
	blocked := []string{
		"you are a fucking idiot",
		"FUCK this",
		"f.u.c.k off",
		"f u c k",
		"fuuuuck",
		"sh1t service",
		"sh!t service",
		"what a shit!",
		"total b1tch",
		"$hit",
		"you nigger",
		"motherfuckers",
		"oya huththa",
		"pakaya",
	}
	for _, text := range blocked {
		if !ContainsObjectionable(text) {
			t.Errorf("want blocked: %q", text)
		}
	}

	allowed := []string{
		"",
		"Beautiful flowers, arrived on time!",
		"Thanks!!! 100% happy, will order again",
		"Scunthorpe delivery was quick",
		"Lovely cocktail glasses",
		"Our Maine Coon loved the toy",
		"Fire retardant candle box",
		"Delivered to Fukuoka",
		"pakka gift, perfect",
		"the class was assessed and passed",
		"Shiitake mushroom hamper",
		"Please call me on 0771234567",
		"Is it spick and span?",
		"a niggling problem with the box",
	}
	for _, text := range allowed {
		if ContainsObjectionable(text) {
			t.Errorf("want allowed: %q", text)
		}
	}
}

func TestCheckText(t *testing.T) {
	clean, rude := "Lovely", "shit"
	if err := checkText(nil, &clean); err != nil {
		t.Fatalf("clean text refused: %v", err)
	}
	if err := checkText(&clean, &rude); err != ErrObjectionableContent {
		t.Fatalf("want ErrObjectionableContent, got %v", err)
	}
}
