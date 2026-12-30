package model

import (
	"encoding/json"
	"strings"
	"time"
)

// FormatTimestamp formats timestamps as ISO-8601 LocalDateTime strings compatible with Spring/Jackson.
func FormatTimestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02T15:04:05.999999")
}

func FormatTimestampPtr(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	s := FormatTimestamp(*t)
	return &s
}

type AuthRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type AuthResponse struct {
	Token string `json:"token"`
	Type  string `json:"type"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

type MeResponse struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

type CameraSpecsDto struct {
	Camera   *string `json:"camera"`
	Lens     *string `json:"lens"`
	Aperture *string `json:"aperture"`
	Shutter  *string `json:"shutter"`
	ISO      *string `json:"iso"`
}

type PhotoDto struct {
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Category       string          `json:"category"`
	Price          float64         `json:"price"`
	ImageURL       string          `json:"imageUrl"`
	ThumbnailURL   string          `json:"thumbnailUrl"`
	Description    *string         `json:"description"`
	Dimensions     *string         `json:"dimensions"`
	TechnicalSheet *string         `json:"technicalSheet"`
	CameraDetails  *CameraSpecsDto `json:"cameraDetails"`
	InStock        bool            `json:"inStock"`
	Badge          *string         `json:"badge"`
	Featured       bool            `json:"featured"`
	X              *float64        `json:"x"`
	Y              *float64        `json:"y"`
	Width          *float64        `json:"width"`
	Height         *float64        `json:"height"`
	Rotation       *float64        `json:"rotation"`
	ZIndex         *int            `json:"zIndex"`
}

type PageResponse[T any] struct {
	Items         []T   `json:"items"`
	Page          int   `json:"page"`
	Size          int   `json:"size"`
	TotalElements int64 `json:"totalElements"`
	TotalPages    int   `json:"totalPages"`
	First         bool  `json:"first"`
	Last          bool  `json:"last"`
}

type PhotoLayoutDto struct {
	ID       string   `json:"id"`
	X        *float64 `json:"x"`
	Y        *float64 `json:"y"`
	Width    *float64 `json:"width"`
	Height   *float64 `json:"height"`
	ZIndex   *int     `json:"zIndex"`
	Rotation *float64 `json:"rotation"`
}

func (p *PhotoLayoutDto) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.ID = readString(raw, "id")
	p.X = readFloatPtr(raw, "x")
	p.Y = readFloatPtr(raw, "y")
	p.Width = readFloatPtr(raw, "width")
	p.Height = readFloatPtr(raw, "height")
	p.ZIndex = readIntPtr(raw, "zIndex", "zindex", "z_index")
	p.Rotation = readFloatPtr(raw, "rotation", "rotate", "rot")
	return nil
}

type ReorderItem struct {
	ID    string `json:"id"`
	Order int    `json:"order"`
}

type ReorderPhotosDto struct {
	Items []ReorderItem `json:"items"`
}

type AlbumPhotoDto struct {
	ID           string   `json:"id"`
	AlbumID      string   `json:"albumId"`
	ImageURL     string   `json:"imageUrl"`
	Caption      *string  `json:"caption"`
	Orientation  string   `json:"orientation"`
	DisplayOrder int      `json:"displayOrder"`
	Order        int      `json:"order"`
	X            *float64 `json:"x"`
	Y            *float64 `json:"y"`
	Width        *float64 `json:"width"`
	Height       *float64 `json:"height"`
	Rotation     *float64 `json:"rotation"`
	ZIndex       *int     `json:"zIndex"`
	CreatedAt    string   `json:"createdAt,omitempty"`
}

type AlbumDto struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Title           string          `json:"title"`
	Subtitle        *string         `json:"subtitle"`
	Category        string          `json:"category"`
	Description     *string         `json:"description"`
	CoverImage      *string         `json:"coverImage"`
	CoverImageURL   *string         `json:"coverImageUrl"`
	DisplayOrder    int             `json:"displayOrder"`
	Order           int             `json:"order"`
	XPos            *float64        `json:"xPos"`
	YPos            *float64        `json:"yPos"`
	Width           *float64        `json:"width"`
	Height          *float64        `json:"height"`
	Rotation        *float64        `json:"rotation"`
	ZIndex          *int            `json:"zIndex"`
	BackgroundColor *string         `json:"backgroundColor"`
	Photos          []AlbumPhotoDto `json:"photos"`
	PhotoURLs       []string        `json:"photoUrls"`
	Count           int             `json:"count"`
	CreatedAt       string          `json:"createdAt,omitempty"`
	UpdatedAt       string          `json:"updatedAt,omitempty"`
}

type AlbumInput struct {
	ID              string
	Name            string
	Subtitle        *string
	Category        *string
	Description     *string
	CoverImage      *string
	DisplayOrder    *int
	XPos            *float64
	YPos            *float64
	Width           *float64
	Height          *float64
	Rotation        *float64
	ZIndex          *int
	BackgroundColor *string
	PhotoURLs       []string
}

func (a *AlbumInput) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	a.ID = readString(raw, "id")
	title := readString(raw, "title")
	name := readString(raw, "name")
	if title != "" {
		a.Name = title
	} else {
		a.Name = name
	}
	a.Subtitle = readStringPtr(raw, "subtitle")
	a.Category = readStringPtr(raw, "category")
	a.Description = readStringPtr(raw, "description")
	if ci := readStringPtr(raw, "coverImageUrl", "coverImage"); ci != nil {
		a.CoverImage = ci
	}
	if ord := readIntPtr(raw, "order"); ord != nil && *ord != 0 {
		a.DisplayOrder = ord
	} else {
		a.DisplayOrder = readIntPtr(raw, "displayOrder", "order")
	}
	a.XPos = readFloatPtr(raw, "xPos", "x", "xpos", "x_pos")
	a.YPos = readFloatPtr(raw, "yPos", "y", "ypos", "y_pos")
	a.Width = readFloatPtr(raw, "width")
	a.Height = readFloatPtr(raw, "height")
	a.Rotation = readFloatPtr(raw, "rotation", "rotate", "rot")
	a.ZIndex = readIntPtr(raw, "zIndex", "zindex", "z_index")
	a.BackgroundColor = readStringPtr(raw, "backgroundColor", "background_color", "bgColor", "bg_color")
	if rawURLs, ok := raw["photoUrls"]; ok {
		var urls []string
		if err := json.Unmarshal(rawURLs, &urls); err == nil {
			a.PhotoURLs = urls
		}
	}
	return nil
}

type AlbumLayoutDto struct {
	ID              string   `json:"id"`
	XPos            *float64 `json:"xPos"`
	YPos            *float64 `json:"yPos"`
	Width           *float64 `json:"width"`
	Height          *float64 `json:"height"`
	Rotation        *float64 `json:"rotation"`
	ZIndex          *int     `json:"zIndex"`
	BackgroundColor *string  `json:"backgroundColor"`
}

func (a *AlbumLayoutDto) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	a.ID = readString(raw, "id")
	a.XPos = readFloatPtr(raw, "xPos", "x", "xpos", "x_pos")
	a.YPos = readFloatPtr(raw, "yPos", "y", "ypos", "y_pos")
	a.Width = readFloatPtr(raw, "width")
	a.Height = readFloatPtr(raw, "height")
	a.Rotation = readFloatPtr(raw, "rotation", "rotate", "rot")
	a.ZIndex = readIntPtr(raw, "zIndex", "zindex", "z_index")
	a.BackgroundColor = readStringPtr(raw, "backgroundColor", "background_color", "bgColor", "bg_color")
	return nil
}

type CoverPhotoDto struct {
	PhotoID     *string `json:"photoId"`
	ImageURL    *string `json:"imageUrl"`
	Title       *string `json:"title"`
	Category    *string `json:"category"`
	Description *string `json:"description"`
	UpdatedAt   string  `json:"updatedAt,omitempty"`
}

type ProfileDto struct {
	Name      string   `json:"name"`
	Title     *string  `json:"title"`
	Location  *string  `json:"location"`
	ImageURL  *string  `json:"imageUrl"`
	Bio       *string  `json:"bio"`
	WhatsApp  *string  `json:"whatsapp"`
	Email     *string  `json:"email"`
	Instagram *string  `json:"instagram"`
	Tags      []string `json:"tags"`
}

type SiteContentDto struct {
	BrandName         *string `json:"brandName"`
	BrandTagline      *string `json:"brandTagline"`
	HeroTitle         *string `json:"heroTitle"`
	HeroSubtitle      *string `json:"heroSubtitle"`
	HeroButtonText    *string `json:"heroButtonText"`
	HeroBgURL         *string `json:"heroBgUrl"`
	MenuHome          *string `json:"menuHome"`
	MenuPortfolio     *string `json:"menuPortfolio"`
	MenuAbout         *string `json:"menuAbout"`
	MenuContact       *string `json:"menuContact"`
	VignettesKicker   *string `json:"vignettesKicker"`
	VignettesTitle    *string `json:"vignettesTitle"`
	VignettesLabel1   *string `json:"vignettesLabel1"`
	VignettesImage1   *string `json:"vignettesImage1"`
	VignettesImage2   *string `json:"vignettesImage2"`
	StoryKickerLeft   *string `json:"storyKickerLeft"`
	StoryKickerRight  *string `json:"storyKickerRight"`
	StoryButtonText   *string `json:"storyButtonText"`
	StoryBgURL        *string `json:"storyBgUrl"`
	StoryPortraitURL  *string `json:"storyPortraitUrl"`
	AboutTitle        *string `json:"aboutTitle"`
	AboutSubtitle     *string `json:"aboutSubtitle"`
	AboutBio          *string `json:"aboutBio"`
	AboutQuote        *string `json:"aboutQuote"`
	AboutImageURL     *string `json:"aboutImageUrl"`
	ContactTitle      *string `json:"contactTitle"`
	ContactSubtitle   *string `json:"contactSubtitle"`
	ContactEmail      *string `json:"contactEmail"`
	ContactPhone      *string `json:"contactPhone"`
	ContactLocation   *string `json:"contactLocation"`
	InstagramHandle   *string `json:"instagramHandle"`
	WhatsAppNumber    *string `json:"whatsappNumber"`
	FooterText        *string `json:"footerText"`
	CopyrightText     *string `json:"copyrightText"`
	PortfolioTitle    *string `json:"portfolioTitle"`
	PortfolioBgColor  *string `json:"portfolioBgColor"`
	GlobalFont        *string `json:"globalFont"`
	SobreMiBgColor    *string `json:"sobreMiBgColor"`
	FaqBgColor        *string `json:"faqBgColor"`
	ContactoBgColor   *string `json:"contactoBgColor"`
	IsFaqVisible      *bool   `json:"isFaqVisible"`
	IsSobreMiVisible  *bool   `json:"isSobreMiVisible"`
	IsContactoVisible *bool   `json:"isContactoVisible"`
}

type ServiceItemDto struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description *string  `json:"description"`
	ImageURL    *string  `json:"imageUrl"`
	Features    []string `json:"features"`
	WhatsAppURL *string  `json:"whatsappUrl"`
	Price       *float64 `json:"price"`
}

type OrderItemRequestDto struct {
	PhotoID  string `json:"photoId"`
	Quantity int    `json:"quantity"`
}

type OrderRequestDto struct {
	CustomerName    string                `json:"customerName"`
	CustomerContact string                `json:"customerContact"`
	Notes           *string               `json:"notes"`
	Items           []OrderItemRequestDto `json:"items"`
}

type OrderItemDto struct {
	ID            int64   `json:"id"`
	PhotoID       string  `json:"photoId"`
	PhotoTitle    string  `json:"photoTitle"`
	PhotoCategory *string `json:"photoCategory"`
	PhotoImageURL *string `json:"photoImageUrl"`
	Quantity      int     `json:"quantity"`
	UnitPrice     float64 `json:"unitPrice"`
	Subtotal      float64 `json:"subtotal"`
}

type OrderDto struct {
	ID              string         `json:"id"`
	CustomerName    string         `json:"customerName"`
	CustomerContact string         `json:"customerContact"`
	Notes           *string        `json:"notes"`
	Status          string         `json:"status"`
	Subtotal        float64        `json:"subtotal"`
	Total           float64        `json:"total"`
	TotalItems      int            `json:"totalItems"`
	Items           []OrderItemDto `json:"items"`
	CreatedAt       string         `json:"createdAt"`
}

type PreferenceResponseDto struct {
	PreferenceID     string `json:"preferenceId"`
	ID               string `json:"id,omitempty"`
	InitPoint        string `json:"initPoint"`
	SandboxInitPoint string `json:"sandboxInitPoint,omitempty"`
}

type CustomAttributeDto struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type PhysicalPhotoDto struct {
	ID               string               `json:"id"`
	Title            string               `json:"title"`
	ImageURL         string               `json:"imageUrl"`
	Price            float64              `json:"price"`
	Currency         string               `json:"currency"`
	IsActive         bool                 `json:"isActive"`
	IsSoldOut        bool                 `json:"isSoldOut"`
	MercadoPagoURL   *string              `json:"mercadoPagoUrl"`
	CustomAttributes []CustomAttributeDto `json:"customAttributes"`
	DisplayOrder     int                  `json:"displayOrder"`
	CreatedAt        string               `json:"createdAt,omitempty"`
}

type BackgroundStyleDto struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type PhysicalStoreConfigDto struct {
	SectionTitle    string             `json:"sectionTitle"`
	SectionSubtitle *string            `json:"sectionSubtitle"`
	BackgroundStyle BackgroundStyleDto `json:"backgroundStyle"`
	WhatsAppNumber  *string            `json:"whatsappNumber"`
	IsVisible       bool               `json:"isVisible"`
}

type ContactMessageDto struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Email     string  `json:"email"`
	Subject   *string `json:"subject"`
	Message   string  `json:"message"`
	Website   string  `json:"website,omitempty"` // Anti-spam honeypot
	Read      bool    `json:"read"`
	CreatedAt string  `json:"createdAt,omitempty"`
}

// JSON helper readers for alias-tolerant unmarshaling.
func readString(raw map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		v, ok := raw[k]
		if !ok || string(v) == "null" {
			continue
		}
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			return s
		}
	}
	return ""
}

func readStringPtr(raw map[string]json.RawMessage, keys ...string) *string {
	for _, k := range keys {
		v, ok := raw[k]
		if !ok || string(v) == "null" {
			continue
		}
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			return &s
		}
	}
	return nil
}

func readFloatPtr(raw map[string]json.RawMessage, keys ...string) *float64 {
	for _, k := range keys {
		v, ok := raw[k]
		if !ok || string(v) == "null" {
			continue
		}
		var f float64
		if err := json.Unmarshal(v, &f); err == nil {
			return &f
		}
	}
	return nil
}

func readIntPtr(raw map[string]json.RawMessage, keys ...string) *int {
	for _, k := range keys {
		v, ok := raw[k]
		if !ok || string(v) == "null" {
			continue
		}
		var n int
		if err := json.Unmarshal(v, &n); err == nil {
			return &n
		}
		var f float64
		if err := json.Unmarshal(v, &f); err == nil {
			n = int(f)
			return &n
		}
	}
	return nil
}

func StrPtr(s string) *string {
	return &s
}

func BoolPtr(b bool) *bool {
	return &b
}

func FloatPtr(f float64) *float64 {
	return &f
}

func IntPtr(i int) *int {
	return &i
}

func TrimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	return &t
}
