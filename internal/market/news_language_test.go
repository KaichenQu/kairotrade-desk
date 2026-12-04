package market

import (
	"testing"

	"kairotrade/internal/core"
)

func TestNewsUsesOriginalOrTranslationWithoutMutatingSharedArticle(t *testing.T) {
	article := M{"title": "通胀放缓", "description": "核心通胀下降", "original_title": "Inflation cooled", "original_description": "Core inflation fell"}
	value := M{"articles": []any{article}}
	for _, tc := range []struct {
		lang        core.Language
		title, desc string
	}{
		{core.English, "Inflation cooled", "Core inflation fell"},
		{core.Chinese, "通胀放缓", "核心通胀下降"},
	} {
		row := obj(arr(localizeNews(value, tc.lang)["articles"])[0])
		if row["title"] != tc.title || row["description"] != tc.desc {
			t.Fatal(row)
		}
	}
	if article["title"] != "通胀放缓" || article["description"] != "核心通胀下降" {
		t.Fatal(article)
	}
}

func TestNewsEnglishStatusAndLocalizedPlaceholders(t *testing.T) {
	for _, tc := range []struct {
		name, storedStatus, original, description string
		lang                                      core.Language
		title, wantDescription, status            string
	}{
		{"English original with Chinese translation", "translated", "Inflation cooled", "Core inflation fell", core.English, "Inflation cooled", "Core inflation fell", "translated"},
		{"English original while Chinese is pending", "pending", "Inflation cooled", "Core inflation fell", core.English, "Inflation cooled", "Core inflation fell", "translated"},
		{"English original without Chinese translation", "unavailable", "Inflation cooled", "", core.English, "Inflation cooled", "", "translated"},
		{"English pending without original", "pending", "", "", core.English, "Preparing English news", "", "pending"},
		{"English unavailable without original", "unavailable", "", "", core.English, "English news unavailable", "", "unavailable"},
		{"English missing original despite Chinese translation", "translated", " ", "", core.English, "English news unavailable", "", "unavailable"},
		{"English requested for Chinese original", "translated", "通胀放缓", "", core.English, "English news unavailable", "", "unavailable"},
		{"Chinese pending with English original", "pending", "Inflation cooled", "", core.Chinese, "正在准备中文新闻", "", "pending"},
		{"Chinese unavailable without original", "unavailable", "", "", core.Chinese, "中文翻译暂不可用", "", "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			article := M{"title": "旧标题", "description": "旧摘要", "original_title": tc.original, "original_description": tc.description, "translation_status": tc.storedStatus}
			value := M{"articles": []any{article}, "translationStatus": tc.storedStatus}
			localized := localizeNews(value, tc.lang)
			row := obj(arr(localized["articles"])[0])
			if row["title"] != tc.title || row["description"] != tc.wantDescription || row["translation_status"] != tc.status {
				t.Fatalf("got %v, want title %q, description %q, and status %q", row, tc.title, tc.wantDescription, tc.status)
			}
			if localized["translationStatus"] != tc.status {
				t.Fatal("feed status did not match article status", localized)
			}
			if article["translation_status"] != tc.storedStatus || value["translationStatus"] != tc.storedStatus {
				t.Fatal("shared status changed", value)
			}
		})
	}
}

func TestNewsEnglishUsesLegacyRawHeadlines(t *testing.T) {
	value := M{"articles": []any{M{"title": "Inflation cooled", "description": "Core inflation fell"}}}
	row := obj(arr(localizeNews(value, core.English)["articles"])[0])
	if row["title"] != "Inflation cooled" || row["description"] != "Core inflation fell" || row["translation_status"] != "translated" {
		t.Fatal(row)
	}
}
