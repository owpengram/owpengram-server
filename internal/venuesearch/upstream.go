package venuesearch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (s *Searcher) get(ctx context.Context, endpoint string, params url.Values) ([]byte, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for k, vs := range params {
		q[k] = vs
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	return s.do(req)
}

func (s *Searcher) post(ctx context.Context, endpoint string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return s.do(req)
}

func (s *Searcher) do(req *http.Request) ([]byte, error) {
	release, err := s.acquire()
	if err != nil {
		return nil, err
	}
	defer release()
	req.Header.Set("User-Agent", UserAgent())
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("upstream response over %d bytes", maxResponseBytes)
	}
	return body, nil
}

// placeFilter is one kind of place the nearby list shows: every value of key
// (values empty) or only the listed values, minus the excluded values.
type placeFilter struct {
	key     string
	values  []string
	exclude []string
}

// nearbyFilters are the places people pick in a location picker. Street
// furniture and infrastructure (ATMs, payment terminals, benches, parking,
// bins, toilets, plaques, ...) is left out even when named: in a city centre
// it would otherwise fill the whole list.
var nearbyFilters = []placeFilter{
	{key: "amenity", exclude: []string{
		"atm", "payment_terminal", "parcel_locker", "vending_machine", "parking", "parking_space",
		"parking_entrance", "bicycle_parking", "motorcycle_parking", "bench", "waste_basket",
		"waste_disposal", "recycling", "telephone", "post_box", "letter_box", "toilets", "shelter",
		"drinking_water", "charging_station", "clock", "bicycle_rental", "compressed_air",
		"water_point", "fountain", "grit_bin", "hunting_stand", "loading_dock", "bbq",
	}},
	{key: "shop", exclude: []string{"vacant"}},
	{key: "tourism", exclude: []string{"information"}},
	{key: "leisure", exclude: []string{
		"picnic_table", "outdoor_seating", "firepit", "slipway", "fitness_station", "bleachers",
		"pitch", "track", "common", "bandstand",
	}},
	{key: "historic", exclude: []string{"memorial", "boundary_stone", "milestone", "wayside_cross", "wayside_shrine"}},
	{key: "office", values: []string{"government", "coworking", "diplomatic", "travel_agent"}},
	{key: "railway", values: []string{"station", "halt"}},
	{key: "aeroway", values: []string{"aerodrome", "terminal"}},
}

// overpassQuery lists the named nearbyFilters places within radius of center.
// The area is scanned once into a set and filtered from there, which is much
// cheaper for the server than one around-scan per filter.
func overpassQuery(center Point, radius, timeoutSeconds int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[out:json][timeout:%d];\nnwr(around:%d,%s,%s)[\"name\"]->.a;\n(\n", timeoutSeconds, radius,
		strconv.FormatFloat(center.Lat, 'f', 6, 64), strconv.FormatFloat(center.Lon, 'f', 6, 64))
	for _, f := range nearbyFilters {
		fmt.Fprintf(&b, "  nwr.a[%q]", f.key)
		if len(f.values) > 0 {
			fmt.Fprintf(&b, "[%q~\"^(%s)$\"]", f.key, strings.Join(f.values, "|"))
		}
		if len(f.exclude) > 0 {
			fmt.Fprintf(&b, "[%q!~\"^(%s)$\"]", f.key, strings.Join(f.exclude, "|"))
		}
		b.WriteString(";\n")
	}
	fmt.Fprintf(&b, ");\nout center %d;\n", overpassElementLimit)
	return b.String()
}

// photonReverseParams asks Photon's /reverse for the nearbyFilters places
// within radius of center, nearest first. Photon ORs the include tags and
// drops anything matching an excluded one.
func photonReverseParams(center Point, radius int) url.Values {
	params := url.Values{
		"lat":    {strconv.FormatFloat(center.Lat, 'f', 6, 64)},
		"lon":    {strconv.FormatFloat(center.Lon, 'f', 6, 64)},
		"limit":  {strconv.Itoa(MaxResults)},
		"radius": {strconv.FormatFloat(float64(radius)/1000, 'f', -1, 64)},
	}
	for _, f := range nearbyFilters {
		if len(f.values) == 0 {
			params.Add("osm_tag", f.key)
		}
		for _, v := range f.values {
			params.Add("osm_tag", f.key+":"+v)
		}
		for _, v := range f.exclude {
			params.Add("osm_tag", "!"+f.key+":"+v)
		}
	}
	return params
}

type overpassResponse struct {
	Elements []struct {
		Type   string  `json:"type"`
		ID     int64   `json:"id"`
		Lat    float64 `json:"lat"`
		Lon    float64 `json:"lon"`
		Center *struct {
			Lat float64 `json:"lat"`
			Lon float64 `json:"lon"`
		} `json:"center"`
		Tags map[string]string `json:"tags"`
	} `json:"elements"`
}

func parseOverpass(body []byte) ([]Venue, error) {
	var resp overpassResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	out := make([]Venue, 0, len(resp.Elements))
	for _, e := range resp.Elements {
		name := strings.TrimSpace(e.Tags["name"])
		if name == "" {
			continue
		}
		lat, lon := e.Lat, e.Lon
		if e.Center != nil {
			lat, lon = e.Center.Lat, e.Center.Lon
		}
		if !validPoint(Point{lat, lon}) {
			continue
		}
		key, value := primaryTag(e.Tags)
		address := addressFromTags(e.Tags)
		if address == "" {
			address = categoryLabel(key, value)
		}
		out = append(out, Venue{
			ID:      e.Type + "/" + strconv.FormatInt(e.ID, 10),
			Title:   name,
			Address: address,
			Type:    VenueType(e.Tags),
			Lat:     lat,
			Lon:     lon,
		})
	}
	return out, nil
}

type photonResponse struct {
	Features []struct {
		Geometry struct {
			Coordinates []float64 `json:"coordinates"`
		} `json:"geometry"`
		Properties struct {
			OSMID       int64  `json:"osm_id"`
			OSMType     string `json:"osm_type"`
			OSMKey      string `json:"osm_key"`
			OSMValue    string `json:"osm_value"`
			Type        string `json:"type"`
			Name        string `json:"name"`
			HouseNumber string `json:"housenumber"`
			Street      string `json:"street"`
			Locality    string `json:"locality"`
			District    string `json:"district"`
			City        string `json:"city"`
			State       string `json:"state"`
			Country     string `json:"country"`
			CountryCode string `json:"countrycode"`
		} `json:"properties"`
	} `json:"features"`
}

// parsePhoton reads a Photon /api or /reverse answer. namedOnly drops bare
// address hits (wanted for a typed address, not for a nearby list).
func parsePhoton(body []byte, namedOnly bool) ([]Venue, error) {
	var resp photonResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	out := make([]Venue, 0, len(resp.Features))
	for _, f := range resp.Features {
		p := f.Properties
		if len(f.Geometry.Coordinates) < 2 {
			continue
		}
		lon, lat := f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]
		if !validPoint(Point{lat, lon}) {
			continue
		}
		osmType := map[string]string{"N": "node", "W": "way", "R": "relation"}[p.OSMType]
		if osmType == "" || p.OSMID == 0 {
			continue
		}
		street := streetLine(p.Street, p.HouseNumber, p.CountryCode)
		city := firstNonEmpty(p.City, p.Locality, p.District)
		title := strings.TrimSpace(p.Name)
		if namedOnly && title == "" {
			continue
		}
		var address string
		if title == "" {
			// A bare address hit: the address is the title, the city the
			// subtitle.
			title = street
			address = joinNonEmpty(", ", city, p.Country)
		} else {
			address = joinNonEmpty(", ", street, city)
			if address == "" {
				// A city/region: say where it is.
				address = joinNonEmpty(", ", p.State, p.Country)
			}
		}
		if title == "" {
			continue
		}
		if address == "" {
			address = categoryLabel(p.OSMKey, p.OSMValue)
		}
		out = append(out, Venue{
			ID:      osmType + "/" + strconv.FormatInt(p.OSMID, 10),
			Title:   title,
			Address: address,
			Type:    VenueType(map[string]string{p.OSMKey: p.OSMValue}),
			Lat:     lat,
			Lon:     lon,
		})
	}
	return out, nil
}

// addressFromTags builds "street housenumber, city" from OSM addr:* tags.
func addressFromTags(tags map[string]string) string {
	if full := strings.TrimSpace(tags["addr:full"]); full != "" {
		return full
	}
	street := firstNonEmpty(tags["addr:street"], tags["addr:place"])
	line := streetLine(street, tags["addr:housenumber"], tags["addr:country"])
	return joinNonEmpty(", ", line, firstNonEmpty(tags["addr:city"], tags["addr:suburb"]))
}

// numberFirstCountries write the house number before the street name.
var numberFirstCountries = map[string]bool{
	"US": true, "GB": true, "CA": true, "AU": true, "NZ": true, "IE": true,
	"FR": true, "IN": true, "PH": true, "SG": true, "MY": true, "ZA": true,
	"LU": true, "IL": true,
}

func streetLine(street, number, country string) string {
	street, number = strings.TrimSpace(street), strings.TrimSpace(number)
	switch {
	case street == "":
		return ""
	case number == "":
		return street
	case numberFirstCountries[strings.ToUpper(strings.TrimSpace(country))]:
		return number + " " + street
	default:
		return street + " " + number
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func joinNonEmpty(sep string, values ...string) string {
	parts := make([]string, 0, len(values))
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, sep)
}
