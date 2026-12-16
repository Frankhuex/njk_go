package service

import (
	"fmt"
	"strings"

	"njk_go/internal/client/pgstore"
	"njk_go/internal/util/utime"
)

func formatReport(stats *pgstore.ReportStats, dayNum int, limit int) string {
	if stats == nil || stats.MessageCount == 0 {
		groupName := "未知群聊"
		if stats != nil && stats.GroupName != "" {
			groupName = stats.GroupName
		}
		return fmt.Sprintf("📊 【%s】暂无消息统计数据。", groupName)
	}

	lines := []string{
		fmt.Sprintf("📊 【%s】全方位数据报告", stats.GroupName),
		fmt.Sprintf("⏳ 统计时段：%s 至 %s", stats.StartDate.Format("2006-01-02 15:04"), stats.EndDate.Format("2006-01-02 15:04")),
		strings.Repeat("-", 30),
		fmt.Sprintf("📈 概况：总计消息(%d条)，日均(%.2f条)", stats.MessageCount, float64(stats.MessageCount)/float64(dayNum)),
		"",
	}

	if len(stats.TopChattedDates) > 0 {
		lines = append(lines, "🔥 【最活跃日期】")
		for i, item := range stats.TopChattedDates {
			lines = append(lines, fmt.Sprintf(" %d. %s (%d条)", i+1, utime.FormatDisplayDate(item.Date), item.Count))
		}
		lines = append(lines, "")
	}

	if len(stats.LatestChatted) > 0 {
		lines = append(lines, "🌙 【熬夜之巅】")
		for i, item := range stats.LatestChatted {
			lines = append(lines, fmt.Sprintf(" %d. %s - %s", i+1, item.FullTime, item.Sender))
		}
		lines = append(lines, "   (注：按凌晨5点结算，越接近5:00排名越靠前)")
		lines = append(lines, "")
	}

	appendUserRankSection := func(title string, items []pgstore.ReportUserCount, unit string) {
		if len(items) == 0 {
			return
		}
		lines = append(lines, title)
		for i, item := range items {
			name := item.Nickname
			if name == "" {
				name = item.UserID
			}
			lines = append(lines, fmt.Sprintf(" %d. %s (%d%s)", i+1, name, item.Count, unit))
		}
		lines = append(lines, "")
	}

	appendUserRankSection("💬 【发言最多】", stats.TopSenders, "条")
	appendUserRankSection("📅 【出勤最多】", stats.TopActiveDaysUsers, "天")
	appendUserRankSection("🖼️ 【发图最多】", stats.TopImageSenders, "张")

	if len(stats.TopAttedUsers) > 0 {
		lines = append(lines, "📢 【被@最多】")
		for i, item := range stats.TopAttedUsers {
			name := item.Nickname
			if name == "" {
				name = item.UserID
			}
			lines = append(lines, fmt.Sprintf(" %d. %s (%d次)", i+1, name, item.Count))
		}
		lines = append(lines, "")
	}

	appendUserRankSection("👍 【贴face最多】", stats.TopEmojiLikers, "次")
	appendUserRankSection("🌟 【被贴face最多】", stats.TopEmojiLikedUsers, "次")

	if len(stats.TopFaces) > 0 {
		lines = append(lines, "😎 【顶流face】")
		for i, item := range stats.TopFaces {
			rendered := fmt.Sprintf("[CQ:face,id=%s]", item.FaceID)
			if emojiChar := strings.TrimSpace(item.EmojiChar); emojiChar != "" {
				rendered = emojiChar
			}
			lines = append(lines, fmt.Sprintf(" %d. %s%s (%d次)", i+1, item.FaceID, rendered, item.Count))
		}
		lines = append(lines, "")
	}

	if stats.TopDuplicateImage != nil && stats.TopDuplicateImage.Count > 1 {
		sender := strings.TrimSpace(stats.TopDuplicateImage.SenderName)
		if sender == "" {
			sender = "有人"
		}
		lines = append(
			lines,
			"🇫🇷 【最常被🇫🇷】",
			fmt.Sprintf(" 🇫🇷%d遍了。%s在%s就🇫🇷了。", stats.TopDuplicateImage.Count, sender, utime.FormatDisplayTime(stats.TopDuplicateImage.FirstSentAt)),
			"",
		)
	}

	if len(stats.TopNailongUsers) > 0 {
		lines = append(lines, "[CQ:face,id=38] 【奶龙大王】")
		for i, item := range stats.TopNailongUsers {
			name := item.Nickname
			if name == "" {
				name = item.UserID
			}
			lines = append(lines, fmt.Sprintf(" %d. %s (%d次)", i+1, name, item.Count))
		}
		lines = append(lines, "")
	}

	if len(stats.TopNailongFinders) > 0 {
		lines = append(lines, "[CQ:face,id=38] 【鉴奶龙大王】")
		for i, item := range stats.TopNailongFinders {
			name := item.Nickname
			if name == "" {
				name = item.UserID
			}
			lines = append(lines, fmt.Sprintf(" %d. %s (%d次)", i+1, name, item.Count))
		}
		lines = append(lines, "")
	}

	if len(stats.TopChattedDates) == 0 &&
		len(stats.LatestChatted) == 0 &&
		len(stats.TopAttedUsers) == 0 &&
		len(stats.TopSenders) == 0 &&
		len(stats.TopActiveDaysUsers) == 0 &&
		len(stats.TopImageSenders) == 0 &&
		len(stats.TopEmojiLikers) == 0 &&
		len(stats.TopEmojiLikedUsers) == 0 &&
		stats.TopDuplicateImage == nil &&
		len(stats.TopFaces) == 0 &&
		len(stats.TopNailongUsers) == 0 &&
		len(stats.TopNailongFinders) == 0 {
		lines = append(lines, fmt.Sprintf("💡 最近 %d 天内暂无可展示的排行数据", limit), "")
	}

	lines = append(lines, strings.Repeat("-", 30), "💡 自动统计报告生成完毕")
	return strings.Join(lines, "\n")
}
