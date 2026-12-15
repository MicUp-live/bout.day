data "aws_cloudfront_cache_policy" "caching_optimized" {
  name = "Managed-CachingOptimized"
}

data "aws_cloudfront_cache_policy" "caching_disabled" {
  name = "Managed-CachingDisabled"
}

data "aws_cloudfront_origin_request_policy" "all_viewer_except_host" {
  name = "Managed-AllViewerExceptHostHeader"
}

resource "aws_cloudfront_origin_access_control" "site" {
  name                              = "${local.name_prefix}-site"
  origin_access_control_origin_type = "s3"
  signing_behavior                  = "always"
  signing_protocol                  = "sigv4"
}

# Two seconds absorbs halftime QR-scan spikes on public reads without making spectators visibly stale.
resource "aws_cloudfront_cache_policy" "public_2s" {
  name        = "${local.name_prefix}-public-2s"
  min_ttl     = 2
  default_ttl = 2
  max_ttl     = 2

  parameters_in_cache_key_and_forwarded_to_origin {
    enable_accept_encoding_brotli = true
    enable_accept_encoding_gzip   = true

    cookies_config {
      cookie_behavior = "none"
    }
    headers_config {
      header_behavior = "none"
    }
    query_strings_config {
      query_string_behavior = "none"
    }
  }
}

# Short TTL keeps /index.html and rewritten SPA routes decoupled from 24h immutable asset caching.
resource "aws_cloudfront_cache_policy" "spa_html" {
  name        = "${local.name_prefix}-spa-html"
  min_ttl     = 0
  default_ttl = 60
  max_ttl     = 300

  parameters_in_cache_key_and_forwarded_to_origin {
    enable_accept_encoding_brotli = true
    enable_accept_encoding_gzip   = true

    cookies_config {
      cookie_behavior = "none"
    }
    headers_config {
      header_behavior = "none"
    }
    query_strings_config {
      query_string_behavior = "none"
    }
  }
}

resource "aws_cloudfront_response_headers_policy" "site_security" {
  name = "${local.name_prefix}-site-security"

  security_headers_config {
    strict_transport_security {
      access_control_max_age_sec = 31536000
      include_subdomains         = true
      preload                    = false
      override                   = true
    }
    content_type_options {
      override = true
    }
    frame_options {
      frame_option = "DENY"
      override     = true
    }
    referrer_policy {
      referrer_policy = "strict-origin-when-cross-origin"
      override        = true
    }
    content_security_policy {
      content_security_policy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data: blob:; connect-src 'self' https://fonts.googleapis.com https://fonts.gstatic.com https://${aws_appsync_api.jamline.dns["HTTP"]} wss://${aws_appsync_api.jamline.dns["REALTIME"]} https://${aws_s3_bucket.site.bucket_regional_domain_name}; object-src 'none'; base-uri 'self'; frame-ancestors 'none'"
      override                = true
    }
  }
}

resource "aws_cloudfront_response_headers_policy" "sponsors_immutable" {
  name = "${local.name_prefix}-sponsors-immutable"

  custom_headers_config {
    items {
      header   = "Cache-Control"
      value    = "max-age=31536000, immutable"
      override = true
    }
  }

  security_headers_config {
    strict_transport_security {
      access_control_max_age_sec = 31536000
      include_subdomains         = true
      override                   = true
    }
    content_type_options {
      override = true
    }
    referrer_policy {
      referrer_policy = "no-referrer"
      override        = true
    }
    content_security_policy {
      # Isolate direct navigation to uploaded SVG/media in an opaque sandbox origin against stored XSS.
      content_security_policy = "sandbox; default-src 'none'; img-src 'self'; style-src 'unsafe-inline'"
      override                = true
    }
  }
}

resource "aws_cloudfront_function" "spa_rewrite" {
  name    = "${local.name_prefix}-spa-rewrite"
  runtime = "cloudfront-js-2.0"
  publish = true
  code    = <<-JS
    function querySuffix(request) {
      var qs = Object.keys(request.querystring || {}).map(function(k) {
        var v = request.querystring[k];
        if (v && v.multiValue && v.multiValue.length > 0) {
          return v.multiValue.map(function(mv) {
            return mv.value ? encodeURIComponent(k) + '=' + encodeURIComponent(mv.value) : encodeURIComponent(k);
          }).join('&');
        }
        return v && v.value ? encodeURIComponent(k) + '=' + encodeURIComponent(v.value) : encodeURIComponent(k);
      }).join('&');
      return qs ? '?' + qs : '';
    }

    function handler(event) {
      var request = event.request;
      var uri = request.uri;
      var host = request.headers.host && request.headers.host.value;

      if (host && host.startsWith('www.')) {
        return {
          statusCode: 301,
          statusDescription: 'Moved Permanently',
          headers: {
            location: { value: 'https://' + host.slice(4) + uri + querySuffix(request) }
          }
        };
      }

      // One homepage URL for crawlers: /index.html would otherwise be a duplicate of /.
      if (uri === '/index.html') {
        return {
          statusCode: 301,
          statusDescription: 'Moved Permanently',
          headers: {
            location: { value: '/' + querySuffix(request) }
          }
        };
      }

      if (uri === '/docs/help' || uri === '/docs/walkthrough' || uri === '/docs/walkthrough/' || uri === '/docs/walkthrough/index.html') {
        return {
          statusCode: 301,
          statusDescription: 'Moved Permanently',
          headers: {
            location: { value: '/docs/help/' }
          }
        };
      }
      if (uri.startsWith('/docs/')) {
        if (uri.endsWith('/')) {
          request.uri = uri + 'index.html';
        }
        return request;
      }
      if (uri.startsWith('/api/') || uri.startsWith('/sponsors/') || uri.startsWith('/assets/')) {
        return request;
      }
      if (/\/[^\/]+\.(css|gif|ico|jpg|jpeg|js|json|map|mjs|png|svg|txt|webp|woff|woff2|webmanifest|xml)$/i.test(uri)) {
        return request;
      }

      // Only the homepage is indexable; every other route gets the shell whose <meta name="robots"> says noindex.
      request.uri = uri === '/' ? '/index.html' : '/app.html';
      return request;
    }
  JS
}

locals {
  api_origin_domain = replace(aws_apigatewayv2_api.jamline.api_endpoint, "https://", "")
}

#trivy:ignore:AVD-AWS-0011 AWS WAF ($5+/mo base) exceeds the $5/mo budget; API Gateway route throttles protect origins.
resource "aws_cloudfront_distribution" "jamline" {
  enabled             = true
  is_ipv6_enabled     = true
  aliases             = local.enable_www ? [local.app_domain, local.www_domain] : [local.app_domain]
  default_root_object = "index.html"
  price_class         = "PriceClass_100"

  origin {
    origin_id                = "site"
    domain_name              = aws_s3_bucket.site.bucket_regional_domain_name
    origin_access_control_id = aws_cloudfront_origin_access_control.site.id
  }

  origin {
    origin_id   = "api"
    domain_name = local.api_origin_domain

    custom_header {
      name  = "X-Origin-Verify"
      value = var.origin_verify_secret
    }

    custom_origin_config {
      http_port              = 80
      https_port             = 443
      origin_protocol_policy = "https-only"
      origin_ssl_protocols   = ["TLSv1.2"]
    }
  }

  default_cache_behavior {
    target_origin_id           = "site"
    viewer_protocol_policy     = "redirect-to-https"
    allowed_methods            = ["GET", "HEAD"]
    cached_methods             = ["GET", "HEAD"]
    compress                   = true
    cache_policy_id            = aws_cloudfront_cache_policy.spa_html.id
    response_headers_policy_id = aws_cloudfront_response_headers_policy.site_security.id

    function_association {
      event_type   = "viewer-request"
      function_arn = aws_cloudfront_function.spa_rewrite.arn
    }
  }

  ordered_cache_behavior {
    path_pattern               = "/index.html"
    target_origin_id           = "site"
    viewer_protocol_policy     = "redirect-to-https"
    allowed_methods            = ["GET", "HEAD"]
    cached_methods             = ["GET", "HEAD"]
    compress                   = true
    cache_policy_id            = aws_cloudfront_cache_policy.spa_html.id
    response_headers_policy_id = aws_cloudfront_response_headers_policy.site_security.id

    function_association {
      event_type   = "viewer-request"
      function_arn = aws_cloudfront_function.spa_rewrite.arn
    }
  }

  ordered_cache_behavior {
    path_pattern               = "/assets/*"
    target_origin_id           = "site"
    viewer_protocol_policy     = "redirect-to-https"
    allowed_methods            = ["GET", "HEAD"]
    cached_methods             = ["GET", "HEAD"]
    compress                   = true
    cache_policy_id            = data.aws_cloudfront_cache_policy.caching_optimized.id
    response_headers_policy_id = aws_cloudfront_response_headers_policy.site_security.id
  }

  ordered_cache_behavior {
    path_pattern           = "/api/bouts/*/public-snapshot"
    target_origin_id       = "api"
    viewer_protocol_policy = "https-only"
    allowed_methods        = ["GET", "HEAD"]
    cached_methods         = ["GET", "HEAD"]
    compress               = true
    cache_policy_id        = aws_cloudfront_cache_policy.public_2s.id
  }

  ordered_cache_behavior {
    path_pattern             = "/api/*"
    target_origin_id         = "api"
    viewer_protocol_policy   = "https-only"
    allowed_methods          = ["DELETE", "GET", "HEAD", "OPTIONS", "PATCH", "POST", "PUT"]
    cached_methods           = ["GET", "HEAD"]
    compress                 = true
    cache_policy_id          = data.aws_cloudfront_cache_policy.caching_disabled.id
    origin_request_policy_id = data.aws_cloudfront_origin_request_policy.all_viewer_except_host.id
  }

  ordered_cache_behavior {
    path_pattern               = "/sponsors/*"
    target_origin_id           = "site"
    viewer_protocol_policy     = "redirect-to-https"
    allowed_methods            = ["GET", "HEAD"]
    cached_methods             = ["GET", "HEAD"]
    compress                   = true
    cache_policy_id            = data.aws_cloudfront_cache_policy.caching_optimized.id
    response_headers_policy_id = aws_cloudfront_response_headers_policy.sponsors_immutable.id
  }

  # Absorb malformed/random-path bot floods at the edge for 5s while keeping auth (403) and transient 5xx uncached.
  dynamic "custom_error_response" {
    for_each = toset([400, 404, 405, 414, 416])
    content {
      error_code            = custom_error_response.value
      error_caching_min_ttl = 5
    }
  }

  dynamic "custom_error_response" {
    for_each = toset([403, 500, 501, 502, 503, 504])
    content {
      error_code            = custom_error_response.value
      error_caching_min_ttl = 0
    }
  }

  restrictions {
    geo_restriction {
      restriction_type = "none"
    }
  }

  viewer_certificate {
    acm_certificate_arn      = aws_acm_certificate_validation.jamline.certificate_arn
    ssl_support_method       = "sni-only"
    minimum_protocol_version = "TLSv1.2_2021"
  }
}
