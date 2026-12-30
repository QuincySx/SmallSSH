package desktop

import (
	"fmt"

	"sshclient/internal/core/approval"
)

func compactApprovalTitle(r approval.Request) string {
	if r.Operation.Kind == "grant" {
		if r.Operation.Grant.Permission == approval.MaintenancePermission {
			return approvalHeading(r)
		}
		if r.Renewal {
			if r.Renewals > 1 {
				return fmt.Sprintf(tr(nil, "会话已过期，允许续期？（连续第 %d 次）"), r.Renewals)
			}
			return tr(nil, "会话已过期，允许续期？")
		}
		return tr(nil, "允许访问服务器？")
	}
	return approvalHeading(r)
}

func approvalApplicant(r approval.Request) (name, note string) {
	if r.OwnerIssued {
		return tr(nil, "本机所有者"), ""
	}
	return reviewText(r.Operation.Client), tr(nil, "名称由申请端提供，未经身份验证")
}
