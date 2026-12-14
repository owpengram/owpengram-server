package venuesearch

import "strings"

// Venue types are Foursquare category icon paths: clients (iOS
// VenueIconResources, Android LocationCell) fetch
// https://ss3.4sqi.net/img/categories_v2/<type>_88.png (or _64) and tint it,
// and iOS colours the pin by the part before the slash ("food", "shops",
// ...). Every value below was checked to exist on that CDN; an unknown one
// would still colour by its group but show no glyph.
const (
	typeDefault = "building/default"
)

// tagKeys is the order OSM keys are consulted in when an object carries
// several (a hotel with a restaurant tag stays a hotel).
var tagKeys = []string{"tourism", "amenity", "shop", "leisure", "historic", "office", "railway", "public_transport", "aeroway", "natural", "place", "highway", "building"}

var amenityTypes = map[string]string{
	"restaurant": "food/default", "fast_food": "food/fastfood", "cafe": "food/cafe",
	"ice_cream": "food/icecream", "food_court": "food/foodcourt",
	"bar": "nightlife/default", "pub": "nightlife/pub", "biergarten": "nightlife/beergarden",
	"nightclub": "nightlife/nightclub", "hookah_lounge": "nightlife/hookahbar",
	"stripclub": "nightlife/stripclub", "karaoke_box": "nightlife/karaoke",
	"cinema": "arts_entertainment/movietheater", "theatre": "arts_entertainment/performingarts_theater",
	"arts_centre": "arts_entertainment/performingarts", "casino": "arts_entertainment/casino",
	"concert_hall": "arts_entertainment/musicvenue", "music_venue": "arts_entertainment/musicvenue",
	"planetarium": "arts_entertainment/museum_science", "events_venue": "building/eventspace",
	"conference_centre": "building/conventioncenter", "exhibition_centre": "building/conventioncenter",
	"community_centre": "building/eventspace", "social_centre": "building/eventspace",
	"library": "building/library", "school": "building/school", "kindergarten": "building/school",
	"childcare": "building/school", "language_school": "building/school", "music_school": "building/school",
	"driving_school": "building/school", "university": "education/default",
	"college": "education/communitycollege", "research_institute": "education/lab",
	"hospital": "building/medical", "clinic": "building/medical", "doctors": "building/medical_doctorsoffice",
	"dentist": "building/medical_dentist", "pharmacy": "shops/pharmacy",
	"veterinary": "building/medical_veterinarian",
	"bank":       "shops/financial", "bureau_de_change": "shops/financial", "money_transfer": "shops/financial",
	"post_office": "building/postoffice", "townhall": "building/cityhall",
	"courthouse": "building/government_courthouse", "police": "building/government",
	"fire_station": "building/government", "embassy": "building/government", "public_building": "building/government",
	"place_of_worship": "building/religious", "monastery": "building/religious",
	"fuel": "shops/gas", "car_wash": "shops/carwash", "car_rental": "shops/automotive",
	"car_sharing": "shops/automotive", "parking": "building/parking",
	"bus_station": "travel/busstation", "ferry_terminal": "travel/ferry_pier", "taxi": "travel/taxi",
	"marketplace": "shops/market", "coworking_space": "building/office_coworkingspace",
	"grave_yard": "parks_outdoors/cemetery", "studio": "arts_entertainment/default",
	"internet_cafe": "food/cafe", "spa": "shops/spa", "sauna": "shops/spa",
	"gym": "building/gym", "dojo": "building/gym",
}

var shopTypes = map[string]string{
	"supermarket": "shops/food_grocery", "grocery": "shops/food_grocery", "greengrocer": "shops/food_grocery",
	"convenience": "shops/conveniencestore", "kiosk": "shops/conveniencestore",
	"bakery": "food/bakery", "pastry": "food/dessert", "confectionery": "food/dessert",
	"butcher": "shops/food_butcher", "alcohol": "shops/food_liquor", "beverages": "shops/food_liquor",
	"wine": "shops/food_wineshop", "cheese": "shops/food_cheese", "farm": "shops/food_farmersmarket",
	"coffee": "food/coffeeshop", "tea": "food/coffeeshop", "ice_cream": "food/icecream",
	"deli": "food/deli", "seafood": "food/seafood",
	"clothes": "shops/apparel", "fashion": "shops/apparel", "boutique": "shops/apparel",
	"shoes": "shops/apparel_shoestore", "books": "shops/bookstore",
	"electronics": "shops/technology", "computer": "shops/technology", "hifi": "shops/technology",
	"mobile_phone": "shops/mobilephoneshop", "hardware": "shops/hardware", "doityourself": "shops/hardware",
	"florist": "shops/flowershop", "garden_centre": "shops/flowershop",
	"hairdresser": "shops/salon_barber", "barber": "shops/salon_barber",
	"beauty": "shops/nailsalon", "cosmetics": "shops/beauty_cosmetic", "perfumery": "shops/beauty_cosmetic",
	"massage": "shops/spa", "tattoo": "shops/default",
	"car": "shops/automotive", "car_repair": "shops/automotive", "car_parts": "shops/automotive",
	"tyres": "shops/automotive", "motorcycle": "shops/automotive",
	"pet": "shops/pet_store", "department_store": "shops/departmentstore", "mall": "shops/mall",
	"variety_store": "shops/discountstore", "discount": "shops/discountstore",
	"jewelry": "shops/jewelry", "sports": "shops/sports_outdoors", "outdoor": "shops/sports_outdoors",
	"bicycle": "shops/bikeshop", "toys": "shops/toys", "furniture": "shops/furniture",
	"laundry": "shops/laundry", "dry_cleaning": "shops/laundry", "gift": "shops/giftshop",
	"stationery": "shops/papergoods", "video_games": "shops/videogames", "antiques": "shops/antique",
	"tobacco": "shops/tobacco", "e-cigarette": "shops/tobacco", "chemist": "shops/pharmacy",
	"optician": "shops/default", "estate_agent": "shops/realestate", "storage_rental": "shops/storage",
	"marketplace": "shops/market",
}

var tourismTypes = map[string]string{
	"hotel": "travel/hotel", "motel": "travel/hotel", "hostel": "travel/hostel",
	"guest_house": "travel/bedandbreakfast", "chalet": "travel/bedandbreakfast",
	"apartment": "building/apartment", "camp_site": "parks_outdoors/campground",
	"caravan_site": "parks_outdoors/campground", "museum": "arts_entertainment/museum",
	"gallery": "arts_entertainment/artgallery", "zoo": "arts_entertainment/zoo",
	"aquarium": "arts_entertainment/aquarium", "theme_park": "arts_entertainment/themepark",
	"attraction": "arts_entertainment/default", "viewpoint": "parks_outdoors/sceniclookout",
	"information": "travel/touristinformation", "artwork": "parks_outdoors/sculpture",
	"picnic_site": "parks_outdoors/default",
}

var leisureTypes = map[string]string{
	"park": "parks_outdoors/park", "garden": "parks_outdoors/garden", "playground": "parks_outdoors/playground",
	"fitness_centre": "building/gym", "sports_centre": "building/gym", "sports_hall": "building/gym",
	"stadium": "arts_entertainment/stadium", "swimming_pool": "parks_outdoors/pool",
	"water_park": "arts_entertainment/waterpark", "beach_resort": "parks_outdoors/beach",
	"golf_course": "parks_outdoors/golfcourse", "miniature_golf": "parks_outdoors/golfcourse",
	"dog_park": "parks_outdoors/dogrun", "marina": "parks_outdoors/harbor",
	"bowling_alley": "arts_entertainment/bowling", "amusement_arcade": "arts_entertainment/arcade",
	"resort": "travel/resort", "dance": "nightlife/default", "ice_rink": "arts_entertainment/default",
	"escape_game": "arts_entertainment/default", "nature_reserve": "parks_outdoors/default",
	"horse_riding": "parks_outdoors/default", "sauna": "shops/spa",
}

var cuisineTypes = map[string]string{
	"pizza": "food/pizza", "burger": "food/burger", "sushi": "food/sushi", "japanese": "food/japanese",
	"italian": "food/italian", "mexican": "food/mexican", "asian": "food/asian", "chinese": "food/asian",
	"indian": "food/indian", "thai": "food/thai", "greek": "food/greek", "korean": "food/korean",
	"vietnamese": "food/vietnamese", "french": "food/french", "steak_house": "food/steakhouse",
	"seafood": "food/seafood", "fish": "food/seafood", "ramen": "food/ramen", "noodle": "food/asian",
	"barbecue": "food/bbq", "bbq": "food/bbq", "turkish": "food/turkish", "kebab": "food/turkish",
	"german": "food/german", "spanish": "food/spanish", "tapas": "food/spanish",
	"russian": "food/russian", "georgian": "food/caucasian", "caucasian": "food/caucasian",
	"armenian": "food/caucasian", "azerbaijani": "food/caucasian",
	"ukrainian": "food/easterneuropean", "polish": "food/easterneuropean", "czech": "food/easterneuropean",
	"vegetarian": "food/vegetarian", "vegan": "food/vegetarian", "ice_cream": "food/icecream",
	"donut": "food/donuts", "coffee_shop": "food/coffeeshop", "breakfast": "food/breakfast",
	"sandwich": "food/deli", "hot_dog": "food/hotdog", "dumpling": "food/dumplings",
	"dumplings": "food/dumplings", "fish_and_chips": "food/fishandchips", "crepe": "food/creperie",
	"salad": "food/salad", "middle_eastern": "food/middleeastern", "lebanese": "food/middleeastern",
	"falafel": "food/falafel", "argentinian": "food/argentinian", "caribbean": "food/caribbean",
	"african": "food/african", "diner": "food/diner", "bagel": "food/bagels",
	"cake": "food/dessert", "dessert": "food/dessert", "juice": "food/juicebar",
	"bubble_tea": "food/juicebar", "chicken": "food/fastfood",
}

// VenueType picks the Foursquare-style category path for an OSM object.
func VenueType(tags map[string]string) string {
	key, value := primaryTag(tags)
	switch key {
	case "amenity":
		switch value {
		case "restaurant", "fast_food", "cafe", "food_court":
			if t := cuisineType(tags["cuisine"]); t != "" {
				return t
			}
		case "bar":
			if strings.Contains(tags["cuisine"], "cocktail") || tags["bar"] == "cocktail" {
				return "nightlife/cocktails"
			}
		case "place_of_worship":
			switch tags["religion"] {
			case "christian":
				return "building/religious_church"
			case "muslim":
				return "building/religious_mosque"
			case "jewish":
				return "building/religious_synagogue"
			case "buddhist", "hindu", "shinto", "taoist", "sikh", "jain":
				return "building/religious_temple"
			}
		}
		if t, ok := amenityTypes[value]; ok {
			return t
		}
		return typeDefault
	case "shop":
		if t, ok := shopTypes[value]; ok {
			return t
		}
		return "shops/default"
	case "tourism":
		if value == "museum" {
			switch tags["museum"] {
			case "art":
				return "arts_entertainment/museum_art"
			case "history", "local", "military", "archaeological":
				return "arts_entertainment/museum_history"
			case "science", "technology", "natural", "transport":
				return "arts_entertainment/museum_science"
			}
		}
		if t, ok := tourismTypes[value]; ok {
			return t
		}
		return "travel/default"
	case "leisure":
		if t, ok := leisureTypes[value]; ok {
			return t
		}
		return "parks_outdoors/default"
	case "historic":
		return "arts_entertainment/historicsite"
	case "office":
		switch value {
		case "coworking":
			return "building/office_coworkingspace"
		case "government", "diplomatic":
			return "building/government"
		case "travel_agent":
			return "travel/default"
		case "estate_agent":
			return "shops/realestate"
		}
		return typeDefault
	case "railway", "public_transport":
		if tags["station"] == "subway" || value == "subway_entrance" {
			return "travel/subway"
		}
		if tags["station"] == "light_rail" || value == "tram_stop" {
			return "travel/lightrail"
		}
		if value == "bus_stop" || (tags["bus"] == "yes" && tags["train"] != "yes") {
			return "travel/busstation"
		}
		return "travel/trainstation"
	case "aeroway":
		if value == "gate" {
			return "travel/airport_gate"
		}
		return "travel/airport"
	case "natural":
		switch value {
		case "beach":
			return "parks_outdoors/beach"
		case "peak", "volcano", "mountain_range", "ridge":
			return "parks_outdoors/mountain"
		case "water", "bay", "spring":
			return "parks_outdoors/lake"
		}
		return "parks_outdoors/default"
	case "place":
		switch value {
		case "suburb", "neighbourhood", "quarter", "borough":
			return "parks_outdoors/neighborhood"
		case "square":
			return "parks_outdoors/plaza"
		case "island", "islet":
			return "parks_outdoors/default"
		}
		return typeDefault
	case "highway":
		if value == "bus_stop" {
			return "travel/busstation"
		}
		return "travel/highway"
	case "building":
		switch value {
		case "house", "detached", "residential", "apartments", "semidetached_house", "terrace":
			return "building/home"
		case "church", "cathedral", "chapel":
			return "building/religious_church"
		case "mosque":
			return "building/religious_mosque"
		case "synagogue":
			return "building/religious_synagogue"
		case "temple":
			return "building/religious_temple"
		case "train_station":
			return "travel/trainstation"
		case "hotel":
			return "travel/hotel"
		}
	}
	return typeDefault
}

func cuisineType(cuisine string) string {
	for _, c := range strings.Split(cuisine, ";") {
		if t, ok := cuisineTypes[strings.ToLower(strings.TrimSpace(c))]; ok {
			return t
		}
	}
	return ""
}

// primaryTag returns the OSM key/value that classifies the object.
func primaryTag(tags map[string]string) (string, string) {
	for _, k := range tagKeys {
		if v := strings.TrimSpace(tags[k]); v != "" && v != "no" {
			if k == "building" && v == "yes" {
				continue
			}
			// tourism=yes/attraction on a shop/restaurant is decoration:
			// prefer the concrete amenity/shop.
			if k == "tourism" && (v == "yes" || v == "attraction") {
				if tags["amenity"] != "" || tags["shop"] != "" {
					continue
				}
			}
			return k, v
		}
	}
	return "", ""
}

// categoryLabel is the English fallback subtitle for a place without an
// address: "fast_food" -> "Fast food".
func categoryLabel(key, value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "yes" {
		switch key {
		case "historic":
			return "Historic site"
		case "shop":
			return "Shop"
		}
		return ""
	}
	r := []rune(strings.ReplaceAll(value, "_", " "))
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}
