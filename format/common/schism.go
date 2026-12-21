package common

import "time"

func SchismDate(version uint16, extended uint32) int {
	days := int(version&0xfff) - 0x50
	if version&0xfff == 0xfff {
		days = int(min(extended, 365000))
	}

	year, month, day := time.Date(2009, 10, 31+days, 0, 0, 0, 0, time.UTC).Date()
	return year*10000 + int(month)*100 + day
}
