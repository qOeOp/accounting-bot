package accountingbot

import (
	"encoding/csv"
	"fmt"
	"strings"
)

type AccountingCSVRow struct {
	CreatedAt    string
	Account      string
	Amount       float64
	ActivityName string
	Level        string
}

func BuildAccountingCSV(rows []AccountingCSVRow) string {
	var builder strings.Builder
	writer := csv.NewWriter(&builder)

	_ = writer.Write([]string{"created_at", "会员账号", "上分金额", "活动名称", "上分级别"})
	for _, row := range rows {
		_ = writer.Write([]string{
			row.CreatedAt,
			row.Account,
			formatAmount(row.Amount),
			row.ActivityName,
			row.Level,
		})
	}
	writer.Flush()
	return builder.String()
}

func formatAmount(value float64) string {
	if value == float64(int64(value)) {
		return fmt.Sprintf("%.0f", value)
	}
	return fmt.Sprintf("%g", value)
}
