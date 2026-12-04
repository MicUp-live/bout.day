resource "aws_dsql_cluster" "jamline" {
  deletion_protection_enabled = true
}

locals {
  dsql_endpoint = "${aws_dsql_cluster.jamline.identifier}.dsql.${var.aws_region}.on.aws"
}
